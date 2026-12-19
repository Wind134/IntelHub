package quant

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"intel-hub/internal/market"
)

var (
	ErrLotRiskExceeded = errors.New("minimum 1 lot exceeds max per-trade risk budget")
	ErrPDTLimitReached = errors.New("US Pattern Day Trader (PDT) 5-day limit reached")
	ErrAShareTPlusOne  = errors.New("A-share T+1 rule prohibits selling shares opened today")
	ErrLimitLocked     = errors.New("A-share price limit reached")
)

type SizingInput struct {
	AccountEquityBase float64
	AvailableCashBase float64
	FXToBase          float64 // Conversion factor from symbol currency to account base currency (default 1.0)
	EntryPrice        float64
	StopLoss          float64
	ATR               float64
	ATRMult           float64
	MaxRiskPct        float64 // Clamped to (0, 1.0]
	LotSize           float64
	MinOrderNotional  float64
}

type SizingResult struct {
	Qty             float64 `json:"qty"`
	StopLoss        float64 `json:"stop_loss"`
	RiskPerUnitBase float64 `json:"risk_per_unit_base"`
	RiskAmountBase  float64 `json:"risk_amount_base"`
	RiskPct         float64 `json:"risk_pct"`
	NotionalBase    float64 `json:"notional_base"`
}

// ComputePositionSize sizes a long entry strictly within the owning execution account's
// risk budget (<= 1.0% of account equity) and floors quantities to exchange lot_size.
// If even 1 lot violates the risk budget, it refuses the trade instead of over-exposing.
func ComputePositionSize(in SizingInput) (SizingResult, error) {
	if in.AccountEquityBase <= 0 || in.AvailableCashBase <= 0 {
		return SizingResult{}, fmt.Errorf("account equity and cash must be positive")
	}
	if in.EntryPrice <= 0 {
		return SizingResult{}, fmt.Errorf("entry price must be positive")
	}
	fx := in.FXToBase
	if fx <= 0 {
		fx = 1.0
	}
	lot := in.LotSize
	if lot <= 0 {
		lot = 1.0
	}
	riskPct := in.MaxRiskPct
	if riskPct <= 0 || riskPct > 1.0 {
		riskPct = 1.0
	}

	stopLoss := in.StopLoss
	if stopLoss <= 0 && in.ATR > 0 {
		mult := in.ATRMult
		if mult <= 0 {
			mult = 2.0
		}
		stopLoss = in.EntryPrice - in.ATR*mult
	}
	if stopLoss <= 0 || stopLoss >= in.EntryPrice {
		return SizingResult{}, fmt.Errorf("invalid stop_loss %.4f for entry %.4f", stopLoss, in.EntryPrice)
	}

	riskPerUnitBase := (in.EntryPrice - stopLoss) * fx
	entryBase := in.EntryPrice * fx
	maxRiskBase := in.AccountEquityBase * (riskPct / 100.0)

	if lot*riskPerUnitBase > maxRiskBase+1e-9 {
		return SizingResult{}, fmt.Errorf("%w: 1 lot risk=%.2f > budget=%.2f (%.2f%%)",
			ErrLotRiskExceeded, lot*riskPerUnitBase, maxRiskBase, riskPct)
	}

	riskAllowedQty := maxRiskBase / riskPerUnitBase
	cashAllowedQty := in.AvailableCashBase / entryBase
	rawQty := math.Min(riskAllowedQty, cashAllowedQty)
	lots := math.Floor((rawQty + 1e-12) / lot)
	qty := lots * lot
	// Normalize floating precision to 8 decimals for fractional crypto lots
	qty = math.Round(qty*1e8) / 1e8

	if qty < lot {
		return SizingResult{}, fmt.Errorf("insufficient buying power for 1 lot (need=%.2f cash=%.2f)",
			lot*entryBase, in.AvailableCashBase)
	}
	notionalBase := qty * entryBase
	if in.MinOrderNotional > 0 && notionalBase < in.MinOrderNotional*fx {
		return SizingResult{}, fmt.Errorf("order notional %.2f below minimum %.2f", notionalBase, in.MinOrderNotional*fx)
	}

	riskAmount := qty * riskPerUnitBase
	return SizingResult{
		Qty:             qty,
		StopLoss:        stopLoss,
		RiskPerUnitBase: riskPerUnitBase,
		RiskAmountBase:  riskAmount,
		RiskPct:         (riskAmount / in.AccountEquityBase) * 100.0,
		NotionalBase:    notionalBase,
	}, nil
}

// CheckUSPDT enforces FINRA Pattern Day Trader limits (<= 3 day trades in 5 business days
// when US account equity is below $25,000), blocking new openings once exhausted.
func CheckUSPDT(accountEquityUSD float64, usedIn5DayWindow int, isEmergencyExit bool) error {
	if accountEquityUSD >= 25000.0 || isEmergencyExit {
		return nil
	}
	if usedIn5DayWindow >= 3 {
		return fmt.Errorf("%w: equity=$%.2f < $25,000 with %d/3 day-trades used",
			ErrPDTLimitReached, accountEquityUSD, usedIn5DayWindow)
	}
	return nil
}

// CNPriceLimitRatio returns the exchange daily price limit ratio for A-share symbols.
func CNPriceLimitRatio(symbol string, isST bool) float64 {
	if isST {
		return 0.05
	}
	code := strings.ToUpper(strings.TrimSpace(symbol))
	if canon, _, c, err := market.NormalizeSymbol(code); err == nil && strings.HasPrefix(canon, "CN:") {
		code = c
	} else {
		code = strings.TrimPrefix(code, "CN:")
	}
	if strings.HasSuffix(code, ".BJ") ||
		strings.HasPrefix(code, "43") ||
		strings.HasPrefix(code, "83") ||
		strings.HasPrefix(code, "87") ||
		strings.HasPrefix(code, "92") {
		return 0.30
	}
	if strings.HasPrefix(code, "300") ||
		strings.HasPrefix(code, "301") ||
		strings.HasPrefix(code, "688") ||
		strings.HasPrefix(code, "689") {
		return 0.20
	}
	return 0.10
}

// CheckCNTradingRules enforces A-share T+1 settlement and board-aware limit-up/limit-down guards.
func CheckCNTradingRules(symbol, side, openedDayKey, currentDayKey string, prevClose, currentPrice float64, isST bool) error {
	if side == "SELL" && openedDayKey != "" && currentDayKey != "" && openedDayKey == currentDayKey {
		return fmt.Errorf("%w (%s)", ErrAShareTPlusOne, currentDayKey)
	}
	if prevClose > 0 && currentPrice > 0 {
		limit := CNPriceLimitRatio(symbol, isST)
		guard := math.Max(0.01, limit-0.002)
		if side == "BUY" && currentPrice >= prevClose*(1.0+guard) {
			return fmt.Errorf("%w: buy blocked near +%.0f%% limit-up (%.2f vs prevClose %.2f)", ErrLimitLocked, limit*100, currentPrice, prevClose)
		}
		if side == "SELL" && currentPrice <= prevClose*(1.0-guard) {
			return fmt.Errorf("%w: sell blocked near -%.0f%% limit-down (%.2f vs prevClose %.2f)", ErrLimitLocked, limit*100, currentPrice, prevClose)
		}
	}
	return nil
}
