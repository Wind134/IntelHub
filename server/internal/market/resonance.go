package market

import (
	"fmt"
	"math"
)

// ResonanceReport summarizes lightweight multi-timeframe technical confirmation (5m / 30m / 1d).
type ResonanceReport struct {
	Symbol            string   `json:"symbol"`
	Market            Market   `json:"market"`
	Score             int      `json:"score"` // 0-100
	Aligned           bool     `json:"aligned"`
	MacroTrendUp      bool     `json:"macro_trend_up"`
	MicroSetupReady   bool     `json:"micro_setup_ready"`
	LatestClose       float64  `json:"latest_close"`
	EMA9_5m           float64  `json:"ema9_5m"`
	EMA21_5m          float64  `json:"ema21_5m"`
	EMA9_30m          float64  `json:"ema9_30m"`
	EMA21_30m         float64  `json:"ema21_30m"`
	ATR               float64  `json:"atr"`
	ADX               float64  `json:"adx"`
	SuggestedStopLoss float64  `json:"suggested_stop_loss"`
	BarsCount5m       int      `json:"bars_count_5m"`
	BarsCount30m      int      `json:"bars_count_30m"`
	BarsCount1d       int      `json:"bars_count_1d"`
	SampleSufficient  bool     `json:"sample_sufficient"`
	SampleWarning     string   `json:"sample_warning,omitempty"`
	Reasons           []string `json:"reasons"`
}

// ComputeEMA computes exponential moving averages for closes, returning the full slice.
func ComputeEMA(values []float64, period int) []float64 {
	if len(values) == 0 || period <= 1 {
		out := make([]float64, len(values))
		copy(out, values)
		return out
	}
	k := 2.0 / float64(period+1)
	out := make([]float64, len(values))
	out[0] = values[0]
	for i := 1; i < len(values); i++ {
		out[i] = values[i]*k + out[i-1]*(1.0-k)
	}
	return out
}

// ComputeATR computes Wilder-style Average True Range over the trailing period bars.
func ComputeATR(bars []Bar, period int) float64 {
	if len(bars) < 2 {
		if len(bars) == 1 {
			return math.Max(0, bars[0].High-bars[0].Low)
		}
		return 0
	}
	if period <= 0 {
		period = 14
	}
	trs := make([]float64, 0, len(bars)-1)
	for i := 1; i < len(bars); i++ {
		h := bars[i].High
		l := bars[i].Low
		pc := bars[i-1].Close
		tr := math.Max(h-l, math.Max(math.Abs(h-pc), math.Abs(l-pc)))
		trs = append(trs, tr)
	}
	n := period
	if len(trs) < n {
		n = len(trs)
	}
	sum := 0.0
	for i := 0; i < n; i++ {
		sum += trs[i]
	}
	atr := sum / float64(n)
	for i := n; i < len(trs); i++ {
		atr = (atr*float64(period-1) + trs[i]) / float64(period)
	}
	return atr
}

// ComputeADX estimates trend strength (0-100) using Wilder directional movement smoothing.
func ComputeADX(bars []Bar, period int) float64 {
	if period <= 1 {
		period = 14
	}
	if len(bars) < period+2 {
		// Fall back to directional efficiency ratio when bar history is short.
		if len(bars) < 4 {
			return 0
		}
		net := math.Abs(bars[len(bars)-1].Close - bars[0].Open)
		path := math.Abs(bars[0].Close - bars[0].Open)
		for i := 1; i < len(bars); i++ {
			path += math.Abs(bars[i].Close - bars[i-1].Close)
		}
		if path <= 0 {
			return 0
		}
		return math.Min(60.0, (net/path)*60.0)
	}

	var trSum, plusSum, minusSum float64
	dxList := make([]float64, 0, len(bars))
	for i := 1; i < len(bars); i++ {
		upMove := bars[i].High - bars[i-1].High
		downMove := bars[i-1].Low - bars[i].Low
		plusDM := 0.0
		if upMove > downMove && upMove > 0 {
			plusDM = upMove
		}
		minusDM := 0.0
		if downMove > upMove && downMove > 0 {
			minusDM = downMove
		}
		tr := math.Max(bars[i].High-bars[i].Low, math.Max(math.Abs(bars[i].High-bars[i-1].Close), math.Abs(bars[i].Low-bars[i-1].Close)))
		if i <= period {
			trSum += tr
			plusSum += plusDM
			minusSum += minusDM
			if i == period && trSum > 0 {
				pdi := 100.0 * plusSum / trSum
				mdi := 100.0 * minusSum / trSum
				if pdi+mdi > 0 {
					dxList = append(dxList, 100.0*math.Abs(pdi-mdi)/(pdi+mdi))
				}
			}
			continue
		}
		trSum = trSum - (trSum / float64(period)) + tr
		plusSum = plusSum - (plusSum / float64(period)) + plusDM
		minusSum = minusSum - (minusSum / float64(period)) + minusDM
		if trSum > 0 {
			pdi := 100.0 * plusSum / trSum
			mdi := 100.0 * minusSum / trSum
			if pdi+mdi > 0 {
				dxList = append(dxList, 100.0*math.Abs(pdi-mdi)/(pdi+mdi))
			}
		}
	}
	if len(dxList) == 0 {
		return 0
	}
	adx := 0.0
	initN := period
	if len(dxList) < initN {
		initN = len(dxList)
	}
	for i := 0; i < initN; i++ {
		adx += dxList[i]
	}
	adx /= float64(initN)
	for i := initN; i < len(dxList); i++ {
		adx = (adx*float64(period-1) + dxList[i]) / float64(period)
	}
	return adx
}

// AnalyzeResonance synthesizes 5m/30m/1d candles from in-memory 1m bars and checks alignment
// without loading Python engines onto the primary VPS.
func AnalyzeResonance(bars *BarStore, symbol string) (ResonanceReport, error) {
	return AnalyzeResonanceWithDaily(bars, symbol, nil)
}

// AnalyzeResonanceWithDaily performs multi-timeframe resonance analysis, preferring external
// daily history when supplied and strictly gating macro claims on sufficient sample counts.
func AnalyzeResonanceWithDaily(bars *BarStore, symbol string, ext1d []Bar) (ResonanceReport, error) {
	if bars == nil {
		return ResonanceReport{}, fmt.Errorf("bar store unavailable")
	}
	canon, mkt, _, err := NormalizeSymbol(symbol)
	if err != nil {
		return ResonanceReport{}, err
	}
	b5, err := bars.Synthesize(canon, "5m")
	if err != nil {
		return ResonanceReport{}, err
	}
	b30, _ := bars.Synthesize(canon, "30m")
	b1d, _ := bars.Synthesize(canon, "1d")
	if len(ext1d) > len(b1d) {
		b1d = ext1d
	}

	if len(b5) == 0 {
		return ResonanceReport{
			Symbol:  canon,
			Market:  mkt,
			Reasons: []string{"insufficient in-memory 1m bars for synthesis"},
		}, nil
	}

	rep := ResonanceReport{
		Symbol:       canon,
		Market:       mkt,
		LatestClose:  b5[len(b5)-1].Close,
		BarsCount5m:  len(b5),
		BarsCount30m: len(b30),
		BarsCount1d:  len(b1d),
	}

	closes5 := make([]float64, len(b5))
	for i, b := range b5 {
		closes5[i] = b.Close
	}
	e9_5 := ComputeEMA(closes5, 9)
	e21_5 := ComputeEMA(closes5, 21)
	rep.EMA9_5m = e9_5[len(e9_5)-1]
	rep.EMA21_5m = e21_5[len(e21_5)-1]

	if len(b30) > 0 {
		closes30 := make([]float64, len(b30))
		for i, b := range b30 {
			closes30[i] = b.Close
		}
		e9_30 := ComputeEMA(closes30, 9)
		e21_30 := ComputeEMA(closes30, 21)
		rep.EMA9_30m = e9_30[len(e9_30)-1]
		rep.EMA21_30m = e21_30[len(e21_30)-1]
	}

	// Choose best ATR/ADX horizon available (prefer 30m for swing noise immunity, fallback 5m)
	if len(b30) >= 6 {
		rep.ATR = ComputeATR(b30, 14)
		rep.ADX = ComputeADX(b30, 14)
	} else {
		rep.ATR = ComputeATR(b5, 14)
		rep.ADX = ComputeADX(b5, 14)
	}
	if rep.ATR <= 0 {
		rep.ATR = rep.LatestClose * 0.015
	}
	rep.SuggestedStopLoss = math.Max(0.0001, rep.LatestClose-2.0*rep.ATR)

	score := 0
	var reasons []string

	// 1. Macro trend guard (strictly gated on real 30m & 1d sample depth)
	var warnings []string
	if len(b5) < 21 {
		warnings = append(warnings, fmt.Sprintf("5m 样本不足(%d/21)", len(b5)))
	}
	if len(b30) < 21 {
		warnings = append(warnings, fmt.Sprintf("30m 样本不足(%d/21)", len(b30)))
	}
	if len(b1d) < 2 {
		warnings = append(warnings, fmt.Sprintf("日线样本不足(%d根)", len(b1d)))
	}
	rep.SampleSufficient = len(warnings) == 0
	if len(warnings) > 0 {
		for i, w := range warnings {
			if i == 0 {
				rep.SampleWarning = w
			} else {
				rep.SampleWarning += " · " + w
			}
		}
	}

	macro30Up := len(b30) >= 10 && rep.LatestClose >= rep.EMA21_30m && rep.EMA9_30m >= rep.EMA21_30m*0.998
	if len(b30) < 10 {
		reasons = append(reasons, fmt.Sprintf("30m 样本不足(%d/21)，暂不确认大周期多头", len(b30)))
	} else if len(b30) < 21 || len(b5) < 21 {
		if macro30Up {
			rep.MacroTrendUp = true
			score += 25 // Capped below 40 until both 5m and 30m have >=21 bars
			reasons = append(reasons, fmt.Sprintf("样本深度不足(5m:%d/21, 30m:%d/21)，大周期上限 25/40", len(b5), len(b30)))
		} else {
			reasons = append(reasons, fmt.Sprintf("30m 均线走弱且样本不足(5m:%d/21, 30m:%d/21)", len(b5), len(b30)))
		}
	} else if len(b1d) < 2 {
		if macro30Up {
			rep.MacroTrendUp = true
			score += 25 // Capped below 40 until >=2 daily candles are available
			reasons = append(reasons, fmt.Sprintf("日线样本不足(%d根)，仅基于 30m 评估（大周期上限 25/40）", len(b1d)))
		} else {
			reasons = append(reasons, fmt.Sprintf("30m 均线走弱且日线样本不足(%d根)", len(b1d)))
		}
	} else {
		lastD := b1d[len(b1d)-1]
		prevD := b1d[len(b1d)-2]
		macro1dOk := lastD.Close >= prevD.Low
		if macro30Up && macro1dOk {
			rep.MacroTrendUp = true
			score += 40
			reasons = append(reasons, "大周期(30m/日线)均线与结构保持多头")
		} else {
			reasons = append(reasons, "大周期结构走弱，防范利好兑现砸盘")
		}
	}

	// 2. Micro 5m momentum / pullback confirmation
	avgVol := 0.0
	startVol := len(b5) - 6
	if startVol < 0 {
		startVol = 0
	}
	for i := startVol; i < len(b5)-1; i++ {
		avgVol += b5[i].Volume
	}
	if len(b5)-1-startVol > 0 {
		avgVol /= float64(len(b5) - 1 - startVol)
	}
	lastVol := b5[len(b5)-1].Volume
	volBreakout := avgVol > 0 && lastVol >= avgVol*1.25 && rep.LatestClose > rep.EMA9_5m
	shrinkPullback := avgVol > 0 && lastVol <= avgVol*0.95 && rep.LatestClose >= rep.EMA21_5m
	if volBreakout || shrinkPullback || (rep.EMA9_5m > rep.EMA21_5m && rep.LatestClose >= rep.EMA9_5m) {
		rep.MicroSetupReady = true
		score += 35
		if volBreakout {
			reasons = append(reasons, "5m放量站上EMA9确认突破")
		} else {
			reasons = append(reasons, "5m缩量回踩EMA21企稳或保持多头排列")
		}
	} else {
		reasons = append(reasons, "5m尚未出现企稳/放量共振信号")
	}

	// 3. Trend strength bonus (ADX >= 20 adds up to 25 points)
	if rep.ADX >= 25 {
		score += 25
		reasons = append(reasons, fmt.Sprintf("趋势强度ADX=%.1f强劲", rep.ADX))
	} else if rep.ADX >= 18 {
		score += 15
		reasons = append(reasons, fmt.Sprintf("趋势强度ADX=%.1f温和", rep.ADX))
	} else {
		score += 5
		reasons = append(reasons, fmt.Sprintf("ADX=%.1f偏震荡", rep.ADX))
	}

	if score > 100 {
		score = 100
	}
	rep.Score = score
	rep.Aligned = rep.SampleSufficient && rep.MacroTrendUp && rep.MicroSetupReady && rep.Score >= 70
	rep.Reasons = reasons
	return rep, nil
}
