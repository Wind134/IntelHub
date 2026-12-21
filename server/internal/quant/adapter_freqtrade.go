package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"intel-hub/internal/ledger"
)

// FreqtradeBrokerAdapter bridges Gateway execution and reconciliation to a Freqtrade REST sidecar.
type FreqtradeBrokerAdapter struct {
	svc *Service
}

func NewFreqtradeBrokerAdapter(svc *Service) *FreqtradeBrokerAdapter {
	return &FreqtradeBrokerAdapter{svc: svc}
}

func (a *FreqtradeBrokerAdapter) Name() string { return "freqtrade" }

func (a *FreqtradeBrokerAdapter) LiveMode(ctx context.Context) (bool, string, error) {
	if a == nil || a.svc == nil {
		return true, "PAPER", fmt.Errorf("freqtrade service not configured")
	}
	cfg, err := a.svc.fetchSidecarConfig(ctx)
	if err != nil {
		return true, "PAPER", err
	}
	if cfg.DryRun {
		return true, "PAPER", nil
	}
	return false, "REAL", nil
}

func canonicalToFreqtradePair(sym string) string {
	s := strings.ToUpper(strings.TrimSpace(sym))
	return strings.TrimPrefix(s, "CRYPTO:")
}

func freqtradePairToCanonical(pair string) string {
	p := strings.ToUpper(strings.TrimSpace(pair))
	if strings.HasPrefix(p, "CRYPTO:") {
		return p
	}
	return "CRYPTO:" + p
}

type freqtradeTradeRow struct {
	TradeID       int64   `json:"trade_id"`
	Pair          string  `json:"pair"`
	IsOpen        bool    `json:"is_open"`
	Amount        float64 `json:"amount"`
	OpenRate      float64 `json:"open_rate"`
	CloseRate     float64 `json:"close_rate"`
	FeeOpenCost   float64 `json:"fee_open_cost"`
	FeeCloseCost  float64 `json:"fee_close_cost"`
	StakeAmount   float64 `json:"stake_amount"`
	ExitReason    string  `json:"exit_reason"`
	Orders        []struct {
		Status   string  `json:"status"`
		Filled   float64 `json:"filled"`
		Average  float64 `json:"average"`
		FtOrder  string  `json:"ft_order_side"`
	} `json:"orders"`
}

func (a *FreqtradeBrokerAdapter) SubmitLimitOrder(ctx context.Context, intent ledger.OrderIntent) (string, error) {
	if a == nil || a.svc == nil {
		return "", fmt.Errorf("freqtrade service not configured")
	}
	pair := canonicalToFreqtradePair(intent.Symbol)
	if pair == "" {
		return "", fmt.Errorf("empty symbol for freqtrade order")
	}
	side := strings.ToUpper(strings.TrimSpace(intent.Side))
	if side == "BUY" {
		body := map[string]any{
			"pair":      pair,
			"side":      "long",
			"ordertype": "limit",
		}
		if intent.LimitPrice > 0 {
			body["price"] = intent.LimitPrice
		}
		stake := intent.Qty * intent.LimitPrice
		if stake <= 0 && intent.RefPrice > 0 {
			stake = intent.Qty * intent.RefPrice
		}
		if stake > 0 {
			body["stakeamount"] = stake
		}
		raw, err := a.svc.sidecarReq(ctx, http.MethodPost, "/api/v1/forceenter", body)
		if err != nil {
			return "", fmt.Errorf("freqtrade forceenter failed: %w", err)
		}
		var resp struct {
			TradeID int64 `json:"trade_id"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil || resp.TradeID <= 0 {
			return "", fmt.Errorf("freqtrade forceenter invalid response: %s", strings.TrimSpace(string(raw)))
		}
		return strconv.FormatInt(resp.TradeID, 10), nil
	}

	if side == "SELL" {
		rawStatus, err := a.svc.sidecarReq(ctx, http.MethodGet, "/api/v1/status", nil)
		if err != nil {
			return "", fmt.Errorf("freqtrade status lookup for exit failed: %w", err)
		}
		var rows []freqtradeTradeRow
		if err := json.Unmarshal(rawStatus, &rows); err != nil {
			return "", fmt.Errorf("freqtrade status decode failed: %w", err)
		}
		var tradeID int64
		for _, tr := range rows {
			if strings.EqualFold(tr.Pair, pair) && tr.TradeID > 0 {
				tradeID = tr.TradeID
				break
			}
		}
		if tradeID <= 0 {
			return "", fmt.Errorf("freqtrade open trade not found for pair %s", pair)
		}
		exitBody := map[string]any{
			"tradeid":   strconv.FormatInt(tradeID, 10),
			"ordertype": "limit",
		}
		if intent.LimitPrice > 0 {
			exitBody["price"] = intent.LimitPrice
		}
		if _, err := a.svc.sidecarReq(ctx, http.MethodPost, "/api/v1/forceexit", exitBody); err != nil {
			return "", fmt.Errorf("freqtrade forceexit failed: %w", err)
		}
		return strconv.FormatInt(tradeID, 10), nil
	}
	return "", fmt.Errorf("unsupported order side %s", intent.Side)
}

func (a *FreqtradeBrokerAdapter) FetchOrderStatus(ctx context.Context, brokerOrderID string) (OrderExecutionStatus, error) {
	if a == nil || a.svc == nil {
		return OrderExecutionStatus{}, fmt.Errorf("freqtrade service not configured")
	}
	id := strings.TrimSpace(brokerOrderID)
	if id == "" {
		return OrderExecutionStatus{}, fmt.Errorf("empty broker order id")
	}
	raw, err := a.svc.sidecarReq(ctx, http.MethodGet, "/api/v1/trade/"+id, nil)
	if err != nil {
		return OrderExecutionStatus{}, fmt.Errorf("freqtrade trade status failed: %w", err)
	}
	var tr freqtradeTradeRow
	if err := json.Unmarshal(raw, &tr); err != nil {
		return OrderExecutionStatus{}, fmt.Errorf("freqtrade trade decode failed: %w", err)
	}
	out := OrderExecutionStatus{
		BrokerOrderID: id,
		Status:        "SUBMITTED",
		FilledQty:     tr.Amount,
		Fee:           tr.FeeOpenCost + tr.FeeCloseCost,
	}
	if !tr.IsOpen {
		if tr.CloseRate > 0 {
			out.Status = "FILLED"
			out.AvgFillPrice = tr.CloseRate
		} else {
			out.Status = "CANCELLED"
			out.AvgFillPrice = tr.OpenRate
		}
		return out, nil
	}
	if tr.Amount > 0 && tr.OpenRate > 0 {
		out.Status = "FILLED"
		out.AvgFillPrice = tr.OpenRate
	}
	for i := len(tr.Orders) - 1; i >= 0; i-- {
		ord := tr.Orders[i]
		st := strings.ToLower(strings.TrimSpace(ord.Status))
		if st == "canceled" || st == "cancelled" || st == "rejected" || st == "expired" {
			if tr.Amount <= 0 {
				out.Status = "CANCELLED"
				out.RejectReason = st
			}
			break
		}
		if st == "open" && tr.Amount <= 0 {
			out.Status = "SUBMITTED"
			break
		}
		if ord.Filled > 0 && ord.Average > 0 {
			out.FilledQty = ord.Filled
			out.AvgFillPrice = ord.Average
			break
		}
	}
	return out, nil
}

func (a *FreqtradeBrokerAdapter) CancelAllOrders(ctx context.Context) error {
	if a == nil || a.svc == nil {
		return fmt.Errorf("freqtrade service not configured")
	}
	_, err := a.svc.sidecarReq(ctx, http.MethodPost, "/api/v1/stopbuy", nil)
	return err
}

func (a *FreqtradeBrokerAdapter) FetchAccountState(ctx context.Context) (float64, map[string]float64, error) {
	if a == nil || a.svc == nil {
		return 0, nil, fmt.Errorf("freqtrade service not configured")
	}
	rawBal, err := a.svc.sidecarReq(ctx, http.MethodGet, "/api/v1/balance", nil)
	if err != nil {
		return 0, nil, fmt.Errorf("freqtrade balance failed: %w", err)
	}
	var bal struct {
		Total float64 `json:"total"`
	}
	if err := json.Unmarshal(rawBal, &bal); err != nil {
		return 0, nil, fmt.Errorf("freqtrade balance decode failed: %w", err)
	}
	rawStatus, err := a.svc.sidecarReq(ctx, http.MethodGet, "/api/v1/status", nil)
	if err != nil {
		return 0, nil, fmt.Errorf("freqtrade status failed: %w", err)
	}
	var rows []freqtradeTradeRow
	if err := json.Unmarshal(rawStatus, &rows); err != nil {
		return 0, nil, fmt.Errorf("freqtrade status decode failed: %w", err)
	}
	pos := make(map[string]float64, len(rows))
	for _, tr := range rows {
		if tr.Amount > 0 && strings.TrimSpace(tr.Pair) != "" {
			canon := freqtradePairToCanonical(tr.Pair)
			pos[canon] += tr.Amount
		}
	}
	return bal.Total, pos, nil
}
