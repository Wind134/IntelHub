package ledger

import "intel-hub/internal/market"

// Account tracks an isolated execution/shadow account's equity, currency, and reconciliation state.
type Account struct {
	AccountID        string  `json:"account_id"`
	Broker           string  `json:"broker"`  // futu | freqtrade | shadow
	TrdEnv           string  `json:"trd_env"` // SIMULATE | REAL | PAPER
	BaseCurrency     string  `json:"base_currency"`
	Equity           float64 `json:"equity"`
	Cash             float64 `json:"cash"`
	ReconcileFrozen  bool    `json:"reconcile_frozen"`
	FrozenReason     string  `json:"frozen_reason,omitempty"`
	LastReconciledAt int64   `json:"last_reconciled_at"`
	UpdatedAt        int64   `json:"updated_at"`
}

// Position holds an active long/short position tracked per execution account.
type Position struct {
	AccountID    string        `json:"account_id"`
	Symbol       string        `json:"symbol"`
	Market       market.Market `json:"market"`
	Side         string        `json:"side"` // LONG | SHORT
	Qty          float64       `json:"qty"`
	AvgCost      float64       `json:"avg_cost"`
	StopLoss     float64       `json:"stop_loss"`
	OpenedDayKey string        `json:"opened_day_key"`
	UpdatedAt    int64         `json:"updated_at"`
}

// OrderIntent represents a fenced, idempotent, TTL-bounded trading intent awaiting approval or submission.
type OrderIntent struct {
	IntentID       string        `json:"intent_id"`
	AccountID      string        `json:"account_id"`
	Symbol         string        `json:"symbol"`
	Market         market.Market `json:"market"`
	Side           string        `json:"side"` // BUY | SELL
	Qty            float64       `json:"qty"`
	RefPrice       float64       `json:"ref_price"`
	LimitPrice     float64       `json:"limit_price"`
	StopLoss       float64       `json:"stop_loss"`
	MaxSlippagePct float64       `json:"max_slippage_pct"`
	ExpectedTrdEnv string        `json:"expected_trd_env"`
	RiskAmountBase float64       `json:"risk_amount_base"`
	RiskPct        float64       `json:"risk_pct"`
	Status          string        `json:"status"` // PENDING | APPROVED | SUBMITTED | PARTIALLY_FILLED | FILLED | CANCELLED | REJECTED | EXPIRED
	BrokerOrderID   string        `json:"broker_order_id,omitempty"`
	FilledQty       float64       `json:"filled_qty"`
	AvgFillPrice    float64       `json:"avg_fill_price"`
	IsEmergencyExit bool          `json:"is_emergency_exit"`
	Mode            string        `json:"mode,omitempty"` // LIVE | SIMULATE | PAPER | OFFLINE_SIM
	Rationale       string        `json:"rationale,omitempty"`
	RejectReason   string        `json:"reject_reason,omitempty"`
	ExpiresAt      int64         `json:"expires_at"`
	CreatedAt      int64         `json:"created_at"`
	UpdatedAt      int64         `json:"updated_at"`
}

// FrozenSignal stores an immutable forward-only AI thesis snapshot for real-time alpha evaluation.
type FrozenSignal struct {
	SignalID         string        `json:"signal_id"`
	EventCode        string        `json:"event_code"`
	Symbol           string        `json:"symbol"`
	Market           market.Market `json:"market"`
	SourceName       string        `json:"source_name"`
	BullCase         string        `json:"bull_case"`
	InvalidationRule string        `json:"invalidation_rule"`
	Confidence       int           `json:"confidence"`
	RefPrice         float64       `json:"ref_price"`
	CreatedAt        int64         `json:"created_at"`
}

// AuditEntry is a single node in the tamper-evident SHA-256 hash chain.
type AuditEntry struct {
	ID          int64  `json:"id"`
	EventType   string `json:"event_type"`
	Actor       string `json:"actor"`
	PayloadJSON string `json:"payload_json"`
	PrevHash    string `json:"prev_hash"`
	EntryHash   string `json:"entry_hash"`
	CreatedAt   int64  `json:"created_at"`
}

// ReconcileResult summarizes a 5-minute account-vs-broker comparison.
type ReconcileResult struct {
	AccountID    string  `json:"account_id"`
	Matched      bool    `json:"matched"`
	LocalEquity  float64 `json:"local_equity"`
	BrokerEquity float64 `json:"broker_equity"`
	DriftSummary string  `json:"drift_summary,omitempty"`
	CheckedAt    int64   `json:"checked_at"`
}
