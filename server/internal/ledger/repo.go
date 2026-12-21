package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

// Repo persists Phase 0+ instruments, per-account shadow ledger, fenced order intents,
// forward-only AI signals, PDT counters, and tamper-evident audit hashes in main SQLite WAL.
// Market-wide 1m bars are intentionally excluded to protect writeMu and backup footprint.
type Repo struct {
	st *store.Store
}

func NewRepo(st *store.Store) *Repo {
	return &Repo{st: st}
}

// Migrate creates quant platform ledger & safety tables idempotently and seeds default paper accounts.
func (r *Repo) Migrate() error {
	if r == nil || r.st == nil || r.st.IsReadOnly() {
		return nil
	}
	const schema = `
CREATE TABLE IF NOT EXISTS q_instruments (
    symbol             TEXT PRIMARY KEY,
    market             TEXT NOT NULL,
    code               TEXT NOT NULL,
    name               TEXT NOT NULL DEFAULT '',
    lot_size           REAL NOT NULL DEFAULT 1,
    price_step         REAL NOT NULL DEFAULT 0.01,
    currency           TEXT NOT NULL,
    min_order_notional REAL NOT NULL DEFAULT 0,
    updated_at         INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS q_accounts (
    account_id         TEXT PRIMARY KEY,
    broker             TEXT NOT NULL,
    trd_env            TEXT NOT NULL,
    base_currency      TEXT NOT NULL,
    equity             REAL NOT NULL,
    cash               REAL NOT NULL,
    reconcile_frozen   INTEGER NOT NULL DEFAULT 0,
    frozen_reason      TEXT NOT NULL DEFAULT '',
    last_reconciled_at INTEGER NOT NULL DEFAULT 0,
    updated_at         INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS q_positions (
    account_id     TEXT NOT NULL,
    symbol         TEXT NOT NULL,
    market         TEXT NOT NULL,
    side           TEXT NOT NULL DEFAULT 'LONG',
    qty            REAL NOT NULL,
    avg_cost       REAL NOT NULL,
    stop_loss      REAL NOT NULL DEFAULT 0,
    opened_day_key TEXT NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (account_id, symbol)
);

CREATE TABLE IF NOT EXISTS q_order_intents (
    intent_id         TEXT PRIMARY KEY,
    account_id        TEXT NOT NULL,
    symbol            TEXT NOT NULL,
    market            TEXT NOT NULL,
    side              TEXT NOT NULL,
    qty               REAL NOT NULL,
    ref_price         REAL NOT NULL,
    limit_price       REAL NOT NULL,
    stop_loss         REAL NOT NULL DEFAULT 0,
    max_slippage_pct  REAL NOT NULL DEFAULT 1.0,
    expected_trd_env  TEXT NOT NULL,
    risk_amount_base  REAL NOT NULL DEFAULT 0,
    risk_pct          REAL NOT NULL DEFAULT 0,
    status            TEXT NOT NULL,
    broker_order_id   TEXT NOT NULL DEFAULT '',
    filled_qty        REAL NOT NULL DEFAULT 0,
    avg_fill_price    REAL NOT NULL DEFAULT 0,
    is_emergency_exit INTEGER NOT NULL DEFAULT 0,
    mode              TEXT NOT NULL DEFAULT '',
    rationale         TEXT NOT NULL DEFAULT '',
    reject_reason     TEXT NOT NULL DEFAULT '',
    expires_at        INTEGER NOT NULL,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_q_intents_status ON q_order_intents(status, created_at DESC);

CREATE TABLE IF NOT EXISTS q_risk_state (
    state_key  TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS q_frozen_signals (
    signal_id         TEXT PRIMARY KEY,
    event_code        TEXT NOT NULL DEFAULT '',
    symbol            TEXT NOT NULL,
    market            TEXT NOT NULL,
    source_name       TEXT NOT NULL DEFAULT '',
    bull_case         TEXT NOT NULL DEFAULT '',
    invalidation_rule TEXT NOT NULL DEFAULT '',
    confidence        INTEGER NOT NULL DEFAULT 0,
    ref_price         REAL NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_q_frozen_created ON q_frozen_signals(created_at DESC);

CREATE TABLE IF NOT EXISTS q_signal_outcomes (
    signal_id            TEXT NOT NULL,
    horizon_days         INTEGER NOT NULL,
    signal_return_pct    REAL NOT NULL,
    benchmark_return_pct REAL NOT NULL,
    excess_return_pct    REAL NOT NULL,
    win                  INTEGER NOT NULL,
    evaluated_at         INTEGER NOT NULL,
    PRIMARY KEY (signal_id, horizon_days)
);
CREATE INDEX IF NOT EXISTS idx_q_outcomes_horizon ON q_signal_outcomes(horizon_days, evaluated_at DESC);

CREATE TABLE IF NOT EXISTS q_pdt_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id TEXT NOT NULL,
    symbol     TEXT NOT NULL,
    day_key    TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_q_pdt_acct_day ON q_pdt_events(account_id, day_key);

CREATE TABLE IF NOT EXISTS q_audit_chain (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    event_type   TEXT NOT NULL,
    actor        TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    prev_hash    TEXT NOT NULL,
    entry_hash   TEXT NOT NULL,
    created_at   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS q_reconcile_logs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id    TEXT NOT NULL,
    matched       INTEGER NOT NULL,
    local_equity  REAL NOT NULL,
    broker_equity REAL NOT NULL,
    drift_summary TEXT NOT NULL DEFAULT '',
    checked_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_q_rec_acct ON q_reconcile_logs(account_id, checked_at DESC);

CREATE TABLE IF NOT EXISTS q_eod_reports (
    report_date             TEXT NOT NULL,
    account_id              TEXT NOT NULL,
    equity                  REAL NOT NULL,
    cash                    REAL NOT NULL,
    daily_pnl               REAL NOT NULL,
    daily_return_pct        REAL NOT NULL,
    max_drawdown_pct        REAL NOT NULL,
    win_rate_pct            REAL NOT NULL,
    total_fees              REAL NOT NULL,
    consecutive_stop_losses INTEGER NOT NULL DEFAULT 0,
    needs_llm_postmortem    INTEGER NOT NULL DEFAULT 0,
    summary_text            TEXT NOT NULL DEFAULT '',
    created_at              INTEGER NOT NULL,
    PRIMARY KEY (report_date, account_id)
);
CREATE INDEX IF NOT EXISTS idx_q_eod_date ON q_eod_reports(report_date DESC);
`
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	if _, err := r.st.WriteDB().Exec(schema); err != nil {
		return fmt.Errorf("ledger migrate: %w", err)
	}

	// Idempotent in-place column upgrades for existing SQLite databases.
	alterStmts := []string{
		`ALTER TABLE q_order_intents ADD COLUMN broker_order_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE q_order_intents ADD COLUMN filled_qty REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE q_order_intents ADD COLUMN avg_fill_price REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE q_order_intents ADD COLUMN is_emergency_exit INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE q_order_intents ADD COLUMN mode TEXT NOT NULL DEFAULT ''`,
	}
	for _, stmt := range alterStmts {
		if _, err := r.st.WriteDB().Exec(stmt); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("ledger migrate alter (%s): %w", stmt, err)
		}
	}

	now := time.Now().Unix()
	seeds := []Account{
		{AccountID: "futu_sim", Broker: "futu", TrdEnv: "SIMULATE", BaseCurrency: "HKD", Equity: 10000, Cash: 10000, UpdatedAt: now},
		{AccountID: "okx_paper", Broker: "okx_shadow", TrdEnv: "PAPER", BaseCurrency: "USDT", Equity: 10000, Cash: 10000, UpdatedAt: now},
		{AccountID: "cn_shadow", Broker: "shadow", TrdEnv: "SIMULATE", BaseCurrency: "RMB", Equity: 100000, Cash: 100000, UpdatedAt: now},
	}
	for _, a := range seeds {
		_, err := r.st.WriteDB().Exec(`
			INSERT OR IGNORE INTO q_accounts(account_id, broker, trd_env, base_currency, equity, cash, reconcile_frozen, frozen_reason, last_reconciled_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, 0, '', 0, ?)
		`, a.AccountID, a.Broker, a.TrdEnv, a.BaseCurrency, a.Equity, a.Cash, a.UpdatedAt)
		if err != nil {
			return fmt.Errorf("seed account %s: %w", a.AccountID, err)
		}
	}

	// Upgrade legacy okx_paper accounts from freqtrade to okx_shadow on existing databases.
	if _, err := r.st.WriteDB().Exec(`
		UPDATE q_accounts SET broker = 'okx_shadow' WHERE account_id = 'okx_paper' AND broker = 'freqtrade'
	`); err != nil {
		return fmt.Errorf("migrate okx_paper broker label: %w", err)
	}

	instSeeds := []market.Instrument{
		{Symbol: "CN:600519.SH", Market: market.MarketCN, Code: "600519.SH", Name: "贵州茅台", LotSize: 100, PriceStep: 0.01, Currency: "RMB"},
		{Symbol: "CN:300750.SZ", Market: market.MarketCN, Code: "300750.SZ", Name: "宁德时代", LotSize: 100, PriceStep: 0.01, Currency: "RMB"},
		{Symbol: "CN:510300.SH", Market: market.MarketCN, Code: "510300.SH", Name: "沪深300ETF", LotSize: 100, PriceStep: 0.001, Currency: "RMB"},
		{Symbol: "HK:00700.HK", Market: market.MarketHK, Code: "00700.HK", Name: "腾讯控股", LotSize: 100, PriceStep: 0.2, Currency: "HKD"},
		{Symbol: "HK:09988.HK", Market: market.MarketHK, Code: "09988.HK", Name: "阿里巴巴-W", LotSize: 100, PriceStep: 0.1, Currency: "HKD"},
		{Symbol: "HK:03690.HK", Market: market.MarketHK, Code: "03690.HK", Name: "美团-W", LotSize: 100, PriceStep: 0.1, Currency: "HKD"},
		{Symbol: "US:AAPL.US", Market: market.MarketUS, Code: "AAPL.US", Name: "Apple", LotSize: 1, PriceStep: 0.01, Currency: "USD"},
		{Symbol: "US:NVDA.US", Market: market.MarketUS, Code: "NVDA.US", Name: "NVIDIA", LotSize: 1, PriceStep: 0.01, Currency: "USD"},
		{Symbol: "US:SPY.US", Market: market.MarketUS, Code: "SPY.US", Name: "SPDR S&P 500 ETF", LotSize: 1, PriceStep: 0.01, Currency: "USD"},
		{Symbol: "CRYPTO:BTC/USDT", Market: market.MarketCrypto, Code: "BTC/USDT", Name: "Bitcoin", LotSize: 0.001, PriceStep: 0.1, Currency: "USDT"},
		{Symbol: "CRYPTO:ETH/USDT", Market: market.MarketCrypto, Code: "ETH/USDT", Name: "Ethereum", LotSize: 0.01, PriceStep: 0.01, Currency: "USDT"},
		{Symbol: "CRYPTO:SOL/USDT", Market: market.MarketCrypto, Code: "SOL/USDT", Name: "Solana", LotSize: 0.1, PriceStep: 0.01, Currency: "USDT"},
	}
	for _, inst := range instSeeds {
		_, err := r.st.WriteDB().Exec(`
			INSERT OR IGNORE INTO q_instruments(symbol, market, code, name, lot_size, price_step, currency, min_order_notional, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, 0, ?)
		`, inst.Symbol, string(inst.Market), inst.Code, inst.Name, inst.LotSize, inst.PriceStep, inst.Currency, now)
		if err != nil {
			return fmt.Errorf("seed instrument %s: %w", inst.Symbol, err)
		}
	}
	return nil
}

func (r *Repo) UpsertInstrument(ctx context.Context, inst market.Instrument) error {
	canon, mkt, code, err := market.NormalizeSymbol(inst.Symbol)
	if err != nil {
		return err
	}
	if inst.LotSize <= 0 {
		inst.LotSize = 1
	}
	if inst.PriceStep <= 0 {
		inst.PriceStep = 0.01
	}
	if strings.TrimSpace(inst.Currency) == "" {
		inst.Currency = market.DefaultCurrency(mkt)
	}
	if inst.UpdatedAt <= 0 {
		inst.UpdatedAt = time.Now().Unix()
	}

	r.st.LockWrite()
	defer r.st.UnlockWrite()
	_, err = r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_instruments(symbol, market, code, name, lot_size, price_step, currency, min_order_notional, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(symbol) DO UPDATE SET
			name=excluded.name,
			lot_size=excluded.lot_size,
			price_step=excluded.price_step,
			currency=excluded.currency,
			min_order_notional=excluded.min_order_notional,
			updated_at=excluded.updated_at
	`, canon, string(mkt), code, strings.TrimSpace(inst.Name), inst.LotSize, inst.PriceStep, strings.ToUpper(strings.TrimSpace(inst.Currency)), inst.MinOrderNotional, inst.UpdatedAt)
	return err
}

func (r *Repo) GetInstrument(ctx context.Context, symbol string) (*market.Instrument, error) {
	canon, _, _, err := market.NormalizeSymbol(symbol)
	if err != nil {
		return nil, err
	}
	var inst market.Instrument
	var mktStr string
	err = r.st.ReadDB().QueryRowContext(ctx, `
		SELECT symbol, market, code, name, lot_size, price_step, currency, min_order_notional, updated_at
		FROM q_instruments WHERE symbol = ?
	`, canon).Scan(&inst.Symbol, &mktStr, &inst.Code, &inst.Name, &inst.LotSize, &inst.PriceStep, &inst.Currency, &inst.MinOrderNotional, &inst.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	inst.Market = market.Market(mktStr)
	return &inst, nil
}

func (r *Repo) UpsertAccount(ctx context.Context, acc Account) error {
	if strings.TrimSpace(acc.AccountID) == "" {
		return fmt.Errorf("account_id required")
	}
	if acc.UpdatedAt <= 0 {
		acc.UpdatedAt = time.Now().Unix()
	}
	frozen := 0
	if acc.ReconcileFrozen {
		frozen = 1
	}
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	_, err := r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_accounts(account_id, broker, trd_env, base_currency, equity, cash, reconcile_frozen, frozen_reason, last_reconciled_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id) DO UPDATE SET
			broker=excluded.broker,
			trd_env=excluded.trd_env,
			base_currency=excluded.base_currency,
			equity=excluded.equity,
			cash=excluded.cash,
			reconcile_frozen=excluded.reconcile_frozen,
			frozen_reason=excluded.frozen_reason,
			last_reconciled_at=excluded.last_reconciled_at,
			updated_at=excluded.updated_at
	`, acc.AccountID, acc.Broker, strings.ToUpper(strings.TrimSpace(acc.TrdEnv)), strings.ToUpper(strings.TrimSpace(acc.BaseCurrency)),
		acc.Equity, acc.Cash, frozen, acc.FrozenReason, acc.LastReconciledAt, acc.UpdatedAt)
	return err
}

func (r *Repo) GetAccount(ctx context.Context, accountID string) (*Account, error) {
	var acc Account
	var frozen int
	err := r.st.ReadDB().QueryRowContext(ctx, `
		SELECT account_id, broker, trd_env, base_currency, equity, cash, reconcile_frozen, frozen_reason, last_reconciled_at, updated_at
		FROM q_accounts WHERE account_id = ?
	`, accountID).Scan(&acc.AccountID, &acc.Broker, &acc.TrdEnv, &acc.BaseCurrency, &acc.Equity, &acc.Cash,
		&frozen, &acc.FrozenReason, &acc.LastReconciledAt, &acc.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	acc.ReconcileFrozen = frozen != 0
	return &acc, nil
}

func (r *Repo) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := r.st.ReadDB().QueryContext(ctx, `
		SELECT account_id, broker, trd_env, base_currency, equity, cash, reconcile_frozen, frozen_reason, last_reconciled_at, updated_at
		FROM q_accounts ORDER BY account_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var acc Account
		var frozen int
		if err := rows.Scan(&acc.AccountID, &acc.Broker, &acc.TrdEnv, &acc.BaseCurrency, &acc.Equity, &acc.Cash,
			&frozen, &acc.FrozenReason, &acc.LastReconciledAt, &acc.UpdatedAt); err != nil {
			return nil, err
		}
		acc.ReconcileFrozen = frozen != 0
		out = append(out, acc)
	}
	return out, rows.Err()
}

func (r *Repo) UpsertPosition(ctx context.Context, p Position) error {
	canon, mkt, _, err := market.NormalizeSymbol(p.Symbol)
	if err != nil {
		return err
	}
	p.Symbol = canon
	if p.Market == "" {
		p.Market = mkt
	}
	if p.UpdatedAt <= 0 {
		p.UpdatedAt = time.Now().Unix()
	}
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	if p.Qty <= 0 {
		_, err = r.st.WriteDB().ExecContext(ctx, `DELETE FROM q_positions WHERE account_id = ? AND symbol = ?`, p.AccountID, p.Symbol)
		return err
	}
	_, err = r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_positions(account_id, symbol, market, side, qty, avg_cost, stop_loss, opened_day_key, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, symbol) DO UPDATE SET
			side=excluded.side,
			qty=excluded.qty,
			avg_cost=excluded.avg_cost,
			stop_loss=excluded.stop_loss,
			opened_day_key=excluded.opened_day_key,
			updated_at=excluded.updated_at
	`, p.AccountID, p.Symbol, string(p.Market), strings.ToUpper(strings.TrimSpace(p.Side)), p.Qty, p.AvgCost, p.StopLoss, p.OpenedDayKey, p.UpdatedAt)
	return err
}

func (r *Repo) GetPosition(ctx context.Context, accountID, symbol string) (*Position, error) {
	canon, _, _, err := market.NormalizeSymbol(symbol)
	if err != nil {
		return nil, err
	}
	var p Position
	var mktStr string
	err = r.st.ReadDB().QueryRowContext(ctx, `
		SELECT account_id, symbol, market, side, qty, avg_cost, stop_loss, opened_day_key, updated_at
		FROM q_positions WHERE account_id = ? AND symbol = ?
	`, accountID, canon).Scan(&p.AccountID, &p.Symbol, &mktStr, &p.Side, &p.Qty, &p.AvgCost, &p.StopLoss, &p.OpenedDayKey, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Market = market.Market(mktStr)
	return &p, nil
}

func (r *Repo) ListPositions(ctx context.Context, accountID string) ([]Position, error) {
	query := `SELECT account_id, symbol, market, side, qty, avg_cost, stop_loss, opened_day_key, updated_at FROM q_positions`
	var args []any
	if strings.TrimSpace(accountID) != "" {
		query += ` WHERE account_id = ?`
		args = append(args, accountID)
	}
	query += ` ORDER BY account_id, symbol`
	rows, err := r.st.ReadDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Position
	for rows.Next() {
		var p Position
		var mktStr string
		if err := rows.Scan(&p.AccountID, &p.Symbol, &mktStr, &p.Side, &p.Qty, &p.AvgCost, &p.StopLoss, &p.OpenedDayKey, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.Market = market.Market(mktStr)
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreateOrderIntent inserts an idempotent order intent; existing IntentID returns the existing record untouched.
func (r *Repo) CreateOrderIntent(ctx context.Context, intent OrderIntent) (OrderIntent, bool, error) {
	if strings.TrimSpace(intent.IntentID) == "" {
		return OrderIntent{}, false, fmt.Errorf("intent_id required")
	}
	now := time.Now().Unix()
	if intent.CreatedAt <= 0 {
		intent.CreatedAt = now
	}
	if intent.UpdatedAt <= 0 {
		intent.UpdatedAt = now
	}
	emgInt := 0
	if intent.IsEmergencyExit {
		emgInt = 1
	}

	r.st.LockWrite()
	defer r.st.UnlockWrite()
	res, err := r.st.WriteDB().ExecContext(ctx, `
		INSERT OR IGNORE INTO q_order_intents(
			intent_id, account_id, symbol, market, side, qty, ref_price, limit_price, stop_loss,
			max_slippage_pct, expected_trd_env, risk_amount_base, risk_pct, status,
			broker_order_id, filled_qty, avg_fill_price, is_emergency_exit, mode,
			rationale, reject_reason, expires_at, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, intent.IntentID, intent.AccountID, intent.Symbol, string(intent.Market), intent.Side, intent.Qty,
		intent.RefPrice, intent.LimitPrice, intent.StopLoss, intent.MaxSlippagePct, intent.ExpectedTrdEnv,
		intent.RiskAmountBase, intent.RiskPct, intent.Status,
		intent.BrokerOrderID, intent.FilledQty, intent.AvgFillPrice, emgInt, intent.Mode,
		intent.Rationale, intent.RejectReason, intent.ExpiresAt, intent.CreatedAt, intent.UpdatedAt)
	if err != nil {
		return OrderIntent{}, false, err
	}
	rowsAff, _ := res.RowsAffected()
	if rowsAff > 0 {
		return intent, true, nil
	}
	existing, err := r.GetOrderIntent(ctx, intent.IntentID)
	if err != nil || existing == nil {
		return OrderIntent{}, false, err
	}
	return *existing, false, nil
}

func scanOrderIntent(scanFn func(dest ...any) error) (OrderIntent, error) {
	var it OrderIntent
	var mktStr string
	var emgInt int
	err := scanFn(&it.IntentID, &it.AccountID, &it.Symbol, &mktStr, &it.Side, &it.Qty, &it.RefPrice,
		&it.LimitPrice, &it.StopLoss, &it.MaxSlippagePct, &it.ExpectedTrdEnv, &it.RiskAmountBase, &it.RiskPct,
		&it.Status, &it.BrokerOrderID, &it.FilledQty, &it.AvgFillPrice, &emgInt, &it.Mode,
		&it.Rationale, &it.RejectReason, &it.ExpiresAt, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		return OrderIntent{}, err
	}
	it.Market = market.Market(mktStr)
	it.IsEmergencyExit = emgInt != 0
	return it, nil
}

const orderIntentSelectCols = `intent_id, account_id, symbol, market, side, qty, ref_price, limit_price, stop_loss,
	max_slippage_pct, expected_trd_env, risk_amount_base, risk_pct, status,
	broker_order_id, filled_qty, avg_fill_price, is_emergency_exit, mode,
	rationale, reject_reason, expires_at, created_at, updated_at`

func (r *Repo) GetOrderIntent(ctx context.Context, intentID string) (*OrderIntent, error) {
	it, err := scanOrderIntent(r.st.ReadDB().QueryRowContext(ctx,
		`SELECT `+orderIntentSelectCols+` FROM q_order_intents WHERE intent_id = ?`, intentID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &it, nil
}

func (r *Repo) UpdateOrderIntentStatus(ctx context.Context, intentID, fromStatus, toStatus, rejectReason string, limitPrice float64) (bool, error) {
	now := time.Now().Unix()
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	var res sql.Result
	var err error
	if limitPrice > 0 {
		res, err = r.st.WriteDB().ExecContext(ctx, `
			UPDATE q_order_intents SET status = ?, reject_reason = ?, limit_price = ?, updated_at = ?
			WHERE intent_id = ? AND status = ?
		`, toStatus, rejectReason, limitPrice, now, intentID, fromStatus)
	} else {
		res, err = r.st.WriteDB().ExecContext(ctx, `
			UPDATE q_order_intents SET status = ?, reject_reason = ?, updated_at = ?
			WHERE intent_id = ? AND status = ?
		`, toStatus, rejectReason, now, intentID, fromStatus)
	}
	if err != nil {
		return false, err
	}
	aff, _ := res.RowsAffected()
	return aff > 0, nil
}

// UpdateOrderIntentExecution updates broker execution fields (broker_order_id, filled_qty, avg_fill_price, status).
// When fromStatus is empty, updates unconditionally by intent_id.
func (r *Repo) UpdateOrderIntentExecution(ctx context.Context, intentID, fromStatus, toStatus, brokerOrderID string, filledQty, avgFillPrice float64, rejectReason string) (bool, error) {
	now := time.Now().Unix()
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	var res sql.Result
	var err error
	if strings.TrimSpace(fromStatus) != "" {
		res, err = r.st.WriteDB().ExecContext(ctx, `
			UPDATE q_order_intents
			SET status = ?,
			    broker_order_id = CASE WHEN ? <> '' THEN ? ELSE broker_order_id END,
			    filled_qty = ?,
			    avg_fill_price = ?,
			    reject_reason = ?,
			    updated_at = ?
			WHERE intent_id = ? AND status = ?
		`, toStatus, brokerOrderID, brokerOrderID, filledQty, avgFillPrice, rejectReason, now, intentID, fromStatus)
	} else {
		res, err = r.st.WriteDB().ExecContext(ctx, `
			UPDATE q_order_intents
			SET status = ?,
			    broker_order_id = CASE WHEN ? <> '' THEN ? ELSE broker_order_id END,
			    filled_qty = ?,
			    avg_fill_price = ?,
			    reject_reason = ?,
			    updated_at = ?
			WHERE intent_id = ?
		`, toStatus, brokerOrderID, brokerOrderID, filledQty, avgFillPrice, rejectReason, now, intentID)
	}
	if err != nil {
		return false, err
	}
	aff, _ := res.RowsAffected()
	return aff > 0, nil
}

func (r *Repo) ListOrderIntents(ctx context.Context, status string, limit int) ([]OrderIntent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `SELECT ` + orderIntentSelectCols + ` FROM q_order_intents`
	var args []any
	if strings.TrimSpace(status) != "" {
		query += ` WHERE status = ?`
		args = append(args, strings.ToUpper(strings.TrimSpace(status)))
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := r.st.ReadDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrderIntent
	for rows.Next() {
		it, err := scanOrderIntent(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// EnsureQMTAccount creates the isolated CN miniQMT simulated account when QMT sidecar is enabled.
func (r *Repo) EnsureQMTAccount(ctx context.Context) error {
	if r.st == nil || r.st.IsReadOnly() {
		return nil
	}
	now := time.Now().Unix()
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	_, err := r.st.WriteDB().ExecContext(ctx, `
		INSERT OR IGNORE INTO q_accounts(account_id, broker, trd_env, base_currency, equity, cash, reconcile_frozen, frozen_reason, last_reconciled_at, updated_at)
		VALUES('cn_qmt', 'qmt', 'SIMULATE', 'RMB', 100000, 100000, 0, '', 0, ?)
	`, now)
	return err
}

// ExpireStaleIntents atomically transitions TTL-expired PENDING intents to EXPIRED so stop-losses never deadlock.
func (r *Repo) ExpireStaleIntents(ctx context.Context, nowUnix int64) (int64, error) {
	if r.st == nil || r.st.IsReadOnly() {
		return 0, nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	res, err := r.st.WriteDB().ExecContext(ctx, `
		UPDATE q_order_intents
		SET status = 'EXPIRED', reject_reason = '审批超过 TTL 自动过期', updated_at = ?
		WHERE status = 'PENDING' AND expires_at > 0 AND expires_at <= ?
	`, nowUnix, nowUnix)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ListRecentNonPendingIntents returns the most recent executed/rejected/expired order intents.
func (r *Repo) ListRecentNonPendingIntents(ctx context.Context, limit int) ([]OrderIntent, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `SELECT ` + orderIntentSelectCols + ` FROM q_order_intents WHERE status != 'PENDING' ORDER BY updated_at DESC, created_at DESC LIMIT ?`
	rows, err := r.st.ReadDB().QueryContext(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrderIntent
	for rows.Next() {
		it, err := scanOrderIntent(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListOrderIntentsByStatuses returns intents for accountID matching any status in statuses.
func (r *Repo) ListOrderIntentsByStatuses(ctx context.Context, accountID string, statuses []string, limit int) ([]OrderIntent, error) {
	return r.listOrderIntentsByStatuses(ctx, accountID, statuses, limit, 200, "created_at ASC")
}

// ListRecentOrderIntentsByStatuses returns the most recently updated matching intents (newest first).
func (r *Repo) ListRecentOrderIntentsByStatuses(ctx context.Context, accountID string, statuses []string, limit int) ([]OrderIntent, error) {
	return r.listOrderIntentsByStatuses(ctx, accountID, statuses, limit, 500, "updated_at DESC, created_at DESC")
}

func (r *Repo) listOrderIntentsByStatuses(ctx context.Context, accountID string, statuses []string, limit, maxLimit int, orderBy string) ([]OrderIntent, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	} else if limit > maxLimit {
		limit = maxLimit
	}
	placeholders := make([]string, len(statuses))
	args := make([]any, 0, len(statuses)+2)
	where := make([]string, 0, 2)
	if strings.TrimSpace(accountID) != "" {
		where = append(where, "account_id = ?")
		args = append(args, accountID)
	}
	for i, s := range statuses {
		placeholders[i] = "?"
		args = append(args, strings.ToUpper(strings.TrimSpace(s)))
	}
	where = append(where, "status IN ("+strings.Join(placeholders, ",")+")")
	args = append(args, limit)
	query := `SELECT ` + orderIntentSelectCols + ` FROM q_order_intents WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + orderBy + ` LIMIT ?`
	rows, err := r.st.ReadDB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrderIntent
	for rows.Next() {
		it, err := scanOrderIntent(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r *Repo) SetRiskState(ctx context.Context, key, valueJSON string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("risk state key required")
	}
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	_, err := r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_risk_state(state_key, value_json, updated_at)
		VALUES(?, ?, ?)
		ON CONFLICT(state_key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at
	`, key, valueJSON, time.Now().Unix())
	return err
}

func (r *Repo) LoadAllRiskState(ctx context.Context) (map[string]string, error) {
	rows, err := r.st.ReadDB().QueryContext(ctx, `SELECT state_key, value_json FROM q_risk_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (r *Repo) RecordPDTEvent(ctx context.Context, accountID, symbol, dayKey string) error {
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	_, err := r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_pdt_events(account_id, symbol, day_key, created_at) VALUES(?, ?, ?, ?)
	`, accountID, symbol, dayKey, time.Now().Unix())
	return err
}

func (r *Repo) CountPDTWindow(ctx context.Context, accountID, minDayKeyInclusive string) (int, error) {
	var cnt int
	err := r.st.ReadDB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM q_pdt_events WHERE account_id = ? AND day_key >= ?
	`, accountID, minDayKeyInclusive).Scan(&cnt)
	return cnt, err
}

func computeAuditHash(prevHash string, createdAt int64, eventType, actor, payloadJSON string) string {
	raw := fmt.Sprintf("%s|%d|%s|%s|%s", prevHash, createdAt, eventType, actor, payloadJSON)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// AppendAudit writes a tamper-evident entry chained to the latest audit SHA-256 digest.
func (r *Repo) AppendAudit(ctx context.Context, eventType, actor string, payload any) (AuditEntry, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return AuditEntry{}, err
	}
	payloadJSON := string(b)
	now := time.Now().Unix()

	r.st.LockWrite()
	defer r.st.UnlockWrite()
	tx, err := r.st.WriteDB().BeginTx(ctx, nil)
	if err != nil {
		return AuditEntry{}, err
	}
	defer func() { _ = tx.Rollback() }()

	prevHash := "GENESIS"
	err = tx.QueryRowContext(ctx, `SELECT entry_hash FROM q_audit_chain ORDER BY id DESC LIMIT 1`).Scan(&prevHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return AuditEntry{}, err
	}
	entryHash := computeAuditHash(prevHash, now, eventType, actor, payloadJSON)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO q_audit_chain(event_type, actor, payload_json, prev_hash, entry_hash, created_at)
		VALUES(?, ?, ?, ?, ?, ?)
	`, eventType, actor, payloadJSON, prevHash, entryHash, now)
	if err != nil {
		return AuditEntry{}, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return AuditEntry{}, err
	}
	return AuditEntry{
		ID:          id,
		EventType:   eventType,
		Actor:       actor,
		PayloadJSON: payloadJSON,
		PrevHash:    prevHash,
		EntryHash:   entryHash,
		CreatedAt:   now,
	}, nil
}

// VerifyAuditChain walks the entire audit table and confirms unbroken SHA-256 linkage.
func (r *Repo) VerifyAuditChain(ctx context.Context) (int, error) {
	rows, err := r.st.ReadDB().QueryContext(ctx, `
		SELECT id, event_type, actor, payload_json, prev_hash, entry_hash, created_at
		FROM q_audit_chain ORDER BY id ASC
	`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	expectedPrev := "GENESIS"
	count := 0
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.EventType, &e.Actor, &e.PayloadJSON, &e.PrevHash, &e.EntryHash, &e.CreatedAt); err != nil {
			return count, err
		}
		if e.PrevHash != expectedPrev {
			return count, fmt.Errorf("audit chain broken at id=%d: prev_hash=%s want=%s", e.ID, e.PrevHash, expectedPrev)
		}
		wantHash := computeAuditHash(e.PrevHash, e.CreatedAt, e.EventType, e.Actor, e.PayloadJSON)
		if e.EntryHash != wantHash {
			return count, fmt.Errorf("audit digest mismatch at id=%d: got=%s want=%s", e.ID, e.EntryHash, wantHash)
		}
		expectedPrev = e.EntryHash
		count++
	}
	return count, rows.Err()
}

func normalizeBrokerSymbol(raw string) string {
	if canon, _, _, err := market.NormalizeSymbol(raw); err == nil {
		return canon
	}
	s := strings.ToUpper(strings.TrimSpace(raw))
	if parts := strings.SplitN(s, ".", 2); len(parts) == 2 {
		prefix, code := parts[0], parts[1]
		var candidate string
		switch prefix {
		case "HK":
			candidate = "HK:" + code
		case "US":
			candidate = "US:" + code
		case "SH", "SZ":
			candidate = fmt.Sprintf("CN:%s.%s", code, prefix)
		}
		if candidate != "" {
			if canon, _, _, err := market.NormalizeSymbol(candidate); err == nil {
				return canon
			}
		}
	}
	return s
}

// ReconcileAccount compares local shadow ledger equity/positions against live broker state
// and automatically freezes the account on any drift.
func (r *Repo) ReconcileAccount(ctx context.Context, accountID string, brokerEquity float64, brokerPositions map[string]float64, equityTol float64) (ReconcileResult, error) {
	acc, err := r.GetAccount(ctx, accountID)
	if err != nil {
		return ReconcileResult{}, err
	}
	if acc == nil {
		return ReconcileResult{}, fmt.Errorf("account %q not found", accountID)
	}
	localPosList, err := r.ListPositions(ctx, accountID)
	if err != nil {
		return ReconcileResult{}, err
	}
	localQty := make(map[string]float64, len(localPosList))
	for _, p := range localPosList {
		localQty[p.Symbol] = p.Qty
	}

	var drifts []string
	if equityTol <= 0 {
		equityTol = 1.0
	}
	if math.Abs(acc.Equity-brokerEquity) > equityTol {
		drifts = append(drifts, fmt.Sprintf("equity local=%.2f broker=%.2f", acc.Equity, brokerEquity))
	}

	normBroker := make(map[string]float64, len(brokerPositions))
	for k, v := range brokerPositions {
		canon := normalizeBrokerSymbol(k)
		normBroker[canon] += v
	}

	seen := make(map[string]bool)
	var keys []string
	for k := range localQty {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range normBroker {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, sym := range keys {
		lq := localQty[sym]
		bq := normBroker[sym]
		if math.Abs(lq-bq) > 1e-6 {
			drifts = append(drifts, fmt.Sprintf("%s qty local=%.4f broker=%.4f", sym, lq, bq))
		}
	}

	now := time.Now().Unix()
	matched := len(drifts) == 0
	summary := strings.Join(drifts, "; ")
	res := ReconcileResult{
		AccountID:    accountID,
		Matched:      matched,
		LocalEquity:  acc.Equity,
		BrokerEquity: brokerEquity,
		DriftSummary: summary,
		CheckedAt:    now,
	}

	matchedInt := 0
	if matched {
		matchedInt = 1
	}
	r.st.LockWrite()
	_, err = r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_reconcile_logs(account_id, matched, local_equity, broker_equity, drift_summary, checked_at)
		VALUES(?, ?, ?, ?, ?, ?)
	`, accountID, matchedInt, acc.Equity, brokerEquity, summary, now)
	if err == nil {
		if !matched {
			_, err = r.st.WriteDB().ExecContext(ctx, `
				UPDATE q_accounts SET reconcile_frozen = 1, frozen_reason = ?, last_reconciled_at = ?, updated_at = ?
				WHERE account_id = ?
			`, "对账不一致自动冻结: "+summary, now, now, accountID)
		} else {
			_, err = r.st.WriteDB().ExecContext(ctx, `
				UPDATE q_accounts SET last_reconciled_at = ?, updated_at = ? WHERE account_id = ?
			`, now, now, accountID)
		}
	}
	r.st.UnlockWrite()
	if err != nil {
		return res, err
	}

	if !matched {
		_, _ = r.AppendAudit(ctx, "reconcile_drift_freeze", "ledger", res)
	}
	return res, nil
}
