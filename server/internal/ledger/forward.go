package ledger

import (
	"context"
	"fmt"
	"strings"
	"time"

	"intel-hub/internal/market"
)

// SignalOutcome records a real forward-only benchmark comparison at 1d, 5d, or 20d.
type SignalOutcome struct {
	SignalID           string  `json:"signal_id"`
	HorizonDays        int     `json:"horizon_days"` // 1 | 5 | 20
	SignalReturnPct    float64 `json:"signal_return_pct"`
	BenchmarkReturnPct float64 `json:"benchmark_return_pct"`
	ExcessReturnPct    float64 `json:"excess_return_pct"`
	Win                bool    `json:"win"`
	EvaluatedAt        int64   `json:"evaluated_at"`
}

// SourcePerformance ranks intelligence sources by forward win rate against market benchmarks.
type SourcePerformance struct {
	SourceName      string  `json:"source_name"`
	HorizonDays     int     `json:"horizon_days"`
	EvaluatedCount  int     `json:"evaluated_count"`
	WinCount        int     `json:"win_count"`
	WinRatePct      float64 `json:"win_rate_pct"`
	AvgExcessPct    float64 `json:"avg_excess_pct"`
	AvgSignalRetPct float64 `json:"avg_signal_ret_pct"`
}

// SaveFrozenSignal persists an immutable forward-only AI thesis snapshot (INSERT OR IGNORE).
func (r *Repo) SaveFrozenSignal(ctx context.Context, sig FrozenSignal) (FrozenSignal, bool, error) {
	if strings.TrimSpace(sig.SignalID) == "" {
		return FrozenSignal{}, false, fmt.Errorf("signal_id required")
	}
	canon, mkt, _, err := market.NormalizeSymbol(sig.Symbol)
	if err != nil {
		return FrozenSignal{}, false, err
	}
	sig.Symbol = canon
	if sig.Market == "" {
		sig.Market = mkt
	}
	if sig.CreatedAt <= 0 {
		sig.CreatedAt = time.Now().Unix()
	}

	r.st.LockWrite()
	defer r.st.UnlockWrite()
	res, err := r.st.WriteDB().ExecContext(ctx, `
		INSERT OR IGNORE INTO q_frozen_signals(
			signal_id, event_code, symbol, market, source_name,
			bull_case, invalidation_rule, confidence, ref_price, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sig.SignalID, sig.EventCode, sig.Symbol, string(sig.Market), strings.TrimSpace(sig.SourceName),
		sig.BullCase, sig.InvalidationRule, sig.Confidence, sig.RefPrice, sig.CreatedAt)
	if err != nil {
		return FrozenSignal{}, false, err
	}
	aff, _ := res.RowsAffected()
	return sig, aff > 0, nil
}

// ListFrozenSignals returns forward-only frozen signals newest-first.
func (r *Repo) ListFrozenSignals(ctx context.Context, symbol string, limit int) ([]FrozenSignal, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `
		SELECT signal_id, event_code, symbol, market, source_name,
		       bull_case, invalidation_rule, confidence, ref_price, created_at
		FROM q_frozen_signals
	`
	var args []any
	if strings.TrimSpace(symbol) != "" {
		canon, _, _, err := market.NormalizeSymbol(symbol)
		if err != nil {
			canon = strings.ToUpper(strings.TrimSpace(symbol))
		}
		q += ` WHERE symbol = ?`
		args = append(args, canon)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := r.st.ReadDB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FrozenSignal{}
	for rows.Next() {
		var s FrozenSignal
		var mktStr string
		if err := rows.Scan(&s.SignalID, &s.EventCode, &s.Symbol, &mktStr, &s.SourceName,
			&s.BullCase, &s.InvalidationRule, &s.Confidence, &s.RefPrice, &s.CreatedAt); err != nil {
			return nil, err
		}
		s.Market = market.Market(mktStr)
		out = append(out, s)
	}
	return out, rows.Err()
}

// HasForwardOutcome reports whether a (signal_id, horizon_days) outcome has already been recorded.
func (r *Repo) HasForwardOutcome(ctx context.Context, signalID string, horizonDays int) (bool, error) {
	var exists int
	err := r.st.ReadDB().QueryRowContext(ctx,
		`SELECT 1 FROM q_signal_outcomes WHERE signal_id = ? AND horizon_days = ? LIMIT 1`,
		signalID, horizonDays,
	).Scan(&exists)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return false, nil
		}
		return false, err
	}
	return exists == 1, nil
}

// RecordForwardOutcome records an observed forward return against the market benchmark at 1d, 5d, or 20d.
func (r *Repo) RecordForwardOutcome(ctx context.Context, signalID string, horizonDays int, signalRetPct, benchRetPct float64) (SignalOutcome, error) {
	if horizonDays != 1 && horizonDays != 5 && horizonDays != 20 {
		return SignalOutcome{}, fmt.Errorf("horizon_days must be 1, 5, or 20 (got %d)", horizonDays)
	}
	excess := signalRetPct - benchRetPct
	win := excess > 0
	winInt := 0
	if win {
		winInt = 1
	}
	now := time.Now().Unix()

	r.st.LockWrite()
	defer r.st.UnlockWrite()
	_, err := r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_signal_outcomes(signal_id, horizon_days, signal_return_pct, benchmark_return_pct, excess_return_pct, win, evaluated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(signal_id, horizon_days) DO UPDATE SET
			signal_return_pct=excluded.signal_return_pct,
			benchmark_return_pct=excluded.benchmark_return_pct,
			excess_return_pct=excluded.excess_return_pct,
			win=excluded.win,
			evaluated_at=excluded.evaluated_at
	`, signalID, horizonDays, signalRetPct, benchRetPct, excess, winInt, now)
	if err != nil {
		return SignalOutcome{}, err
	}
	return SignalOutcome{
		SignalID:           signalID,
		HorizonDays:        horizonDays,
		SignalReturnPct:    signalRetPct,
		BenchmarkReturnPct: benchRetPct,
		ExcessReturnPct:    excess,
		Win:                win,
		EvaluatedAt:        now,
	}, nil
}

// ListSourceLeaderboard ranks intelligence sources by genuine forward alpha at the requested horizon.
func (r *Repo) ListSourceLeaderboard(ctx context.Context, horizonDays int) ([]SourcePerformance, error) {
	if horizonDays != 1 && horizonDays != 5 && horizonDays != 20 {
		horizonDays = 5
	}
	rows, err := r.st.ReadDB().QueryContext(ctx, `
		SELECT COALESCE(NULLIF(TRIM(f.source_name), ''), 'unknown') AS src,
		       COUNT(*) AS cnt,
		       SUM(o.win) AS wins,
		       AVG(o.excess_return_pct) AS avg_excess,
		       AVG(o.signal_return_pct) AS avg_ret
		FROM q_signal_outcomes o
		JOIN q_frozen_signals f ON f.signal_id = o.signal_id
		WHERE o.horizon_days = ?
		GROUP BY src
		ORDER BY (CAST(SUM(o.win) AS REAL) / COUNT(*)) DESC, avg_excess DESC
	`, horizonDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []SourcePerformance{}
	for rows.Next() {
		var sp SourcePerformance
		sp.HorizonDays = horizonDays
		if err := rows.Scan(&sp.SourceName, &sp.EvaluatedCount, &sp.WinCount, &sp.AvgExcessPct, &sp.AvgSignalRetPct); err != nil {
			return nil, err
		}
		if sp.EvaluatedCount > 0 {
			sp.WinRatePct = float64(sp.WinCount) / float64(sp.EvaluatedCount) * 100.0
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}
