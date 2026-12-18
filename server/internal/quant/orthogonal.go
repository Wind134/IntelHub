package quant

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
)

var (
	ErrRegimeExposureCap = errors.New("account exposure cap reached under current market ADX regime")
	ErrSectorCrowded     = errors.New("sector crowding extreme: new BUY blocked")
	ErrLossCooldown      = errors.New("symbol in post-loss cooldown period")
)

// RegimeExposure maps market ADX & volatility to maximum allowed portfolio exposure (hikyuu EV module).
type RegimeExposure struct {
	Market         market.Market `json:"market"`
	Regime         string        `json:"regime"` // BULL_TREND | NEUTRAL | WEAK_CHOP | STRESS_DEFENSIVE
	ADX            float64       `json:"adx"`
	VolatilityPct  float64       `json:"volatility_pct"`
	MaxExposurePct float64       `json:"max_exposure_pct"` // 0.0 .. 1.0
}

// EvaluateMarketRegime classifies broad market trend/volatility into exposure caps (100% / 60% / 30% / 0%).
func EvaluateMarketRegime(mkt market.Market, adx, volatilityPct float64) RegimeExposure {
	rep := RegimeExposure{
		Market:        mkt,
		ADX:           adx,
		VolatilityPct: volatilityPct,
	}
	switch {
	case volatilityPct >= 4.5:
		rep.Regime = "STRESS_DEFENSIVE"
		rep.MaxExposurePct = 0.0
	case adx >= 25.0 && volatilityPct < 3.0:
		rep.Regime = "BULL_TREND"
		rep.MaxExposurePct = 1.0
	case adx >= 18.0:
		rep.Regime = "NEUTRAL"
		rep.MaxExposurePct = 0.60
	default:
		rep.Regime = "WEAK_CHOP"
		rep.MaxExposurePct = 0.30
	}
	return rep
}

// CrowdingDecision implements sector overheating protection (KHunter sector crowding gate).
type CrowdingDecision struct {
	Sector     string  `json:"sector"`
	Percentile float64 `json:"percentile"`
	Action     string  `json:"action"` // ALLOW | STOP_BUY | FORCE_TRIM
	BlockBuy   bool    `json:"block_buy"`
	ForceTrim  bool    `json:"force_trim"`
}

func EvaluateSectorCrowding(sector string, pctile float64) CrowdingDecision {
	d := CrowdingDecision{
		Sector:     strings.TrimSpace(sector),
		Percentile: pctile,
		Action:     "ALLOW",
	}
	if pctile >= 99.0 {
		d.Action = "FORCE_TRIM"
		d.BlockBuy = true
		d.ForceTrim = true
	} else if pctile >= 96.0 {
		d.Action = "STOP_BUY"
		d.BlockBuy = true
	}
	return d
}

// ExitConfig configures the KHunter-inspired multi-rule exit engine (ST/TP orthogonal module).
type ExitConfig struct {
	TrailingActivatePct float64 `json:"trailing_activate_pct"` // Gain % to arm trailing stop (default 2.0)
	TrailingStrongPct   float64 `json:"trailing_strong_pct"`   // Wider trail when ADX >= 25 (default 3.5)
	TrailingWeakPct     float64 `json:"trailing_weak_pct"`     // Tighter trail when ADX < 25 (default 1.8)
	StaleMaxDays        int     `json:"stale_max_days"`        // Exit flat laggards after N days (default 10)
	StaleMinGainPct     float64 `json:"stale_min_gain_pct"`    // Required gain % to avoid stale exit (default 1.5)
	LossCooldownDays    int     `json:"loss_cooldown_days"`    // Re-entry block days after stop loss (default 3)
}

func DefaultExitConfig() ExitConfig {
	return ExitConfig{
		TrailingActivatePct: 2.0,
		TrailingStrongPct:   3.5,
		TrailingWeakPct:     1.8,
		StaleMaxDays:        10,
		StaleMinGainPct:     1.5,
		LossCooldownDays:    3,
	}
}

type ExitDecision struct {
	Symbol        string  `json:"symbol"`
	ShouldExit    bool    `json:"should_exit"`
	Reason        string  `json:"reason,omitempty"` // STOP_LOSS | ELASTIC_TRAILING_STOP | STALE_TIMEOUT
	EffectiveStop float64 `json:"effective_stop"`
	GainPct       float64 `json:"gain_pct"`
	Detail        string  `json:"detail,omitempty"`
}

// EvaluatePositionExit checks fixed stop-loss, ADX-elastic trailing stop, and stale holding timeout.
func EvaluatePositionExit(pos ledger.Position, currentPrice, highWater, adx float64, now time.Time, cfg ExitConfig) ExitDecision {
	if cfg.TrailingActivatePct <= 0 {
		cfg = DefaultExitConfig()
	}
	dec := ExitDecision{
		Symbol:        pos.Symbol,
		EffectiveStop: pos.StopLoss,
	}
	if currentPrice <= 0 || pos.AvgCost <= 0 || pos.Qty <= 0 {
		return dec
	}
	gainPct := (currentPrice - pos.AvgCost) / pos.AvgCost * 100.0
	dec.GainPct = gainPct

	// 1. Fixed hard stop-loss
	if pos.StopLoss > 0 && currentPrice <= pos.StopLoss {
		dec.ShouldExit = true
		dec.Reason = "STOP_LOSS"
		dec.Detail = fmt.Sprintf("现价 %.4f <= 固定止损 %.4f", currentPrice, pos.StopLoss)
		return dec
	}

	// 2. ADX-elastic trailing stop once unrealized gain reaches TrailingActivatePct
	peak := highWater
	if currentPrice > peak {
		peak = currentPrice
	}
	peakGainPct := (peak - pos.AvgCost) / pos.AvgCost * 100.0
	if peakGainPct >= cfg.TrailingActivatePct {
		trailPct := cfg.TrailingWeakPct
		if adx >= 25.0 {
			trailPct = cfg.TrailingStrongPct
		}
		trailStop := peak * (1.0 - trailPct/100.0)
		if trailStop > dec.EffectiveStop {
			dec.EffectiveStop = trailStop
		}
		if currentPrice <= dec.EffectiveStop {
			dec.ShouldExit = true
			dec.Reason = "ELASTIC_TRAILING_STOP"
			dec.Detail = fmt.Sprintf("高点 %.4f 回撤 %.2f%% 触发弹性止盈 (ADX=%.1f)", peak, trailPct, adx)
			return dec
		}
	}

	// 3. Stale position timeout when opened_day_key is older than StaleMaxDays without sufficient progress
	if cfg.StaleMaxDays > 0 && pos.OpenedDayKey != "" {
		if opened, err := time.Parse("2006-01-02", pos.OpenedDayKey); err == nil {
			heldDays := int(now.UTC().Sub(opened).Hours() / 24.0)
			if heldDays >= cfg.StaleMaxDays && gainPct < cfg.StaleMinGainPct {
				dec.ShouldExit = true
				dec.Reason = "STALE_TIMEOUT"
				dec.Detail = fmt.Sprintf("持仓 %d 天涨幅仅 %.2f%% < %.2f%%，资金效率过低自动离场", heldDays, gainPct, cfg.StaleMinGainPct)
				return dec
			}
		}
	}

	return dec
}
