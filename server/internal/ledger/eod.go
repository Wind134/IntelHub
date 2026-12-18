package ledger

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"intel-hub/internal/market"
)

// EODInput provides deterministic closing settlement inputs (0 LLM tokens consumed).
type EODInput struct {
	ReportDate            string  `json:"report_date"` // YYYY-MM-DD
	AccountID             string  `json:"account_id"`
	PrevEquity            float64 `json:"prev_equity"`
	PeakEquity            float64 `json:"peak_equity"`
	Wins                  int     `json:"wins"`
	Losses                int     `json:"losses"`
	TotalFees             float64 `json:"total_fees"`
	ConsecutiveStopLosses int     `json:"consecutive_stop_losses"`
}

// EODReport captures daily shadow/paper NAV, fees, drawdown, win rate, and postmortem trigger flag.
type EODReport struct {
	ReportDate            string  `json:"report_date"`
	AccountID             string  `json:"account_id"`
	Equity                float64 `json:"equity"`
	Cash                  float64 `json:"cash"`
	DailyPnL              float64 `json:"daily_pnl"`
	DailyReturnPct        float64 `json:"daily_return_pct"`
	MaxDrawdownPct        float64 `json:"max_drawdown_pct"`
	WinRatePct            float64 `json:"win_rate_pct"`
	TotalFees             float64 `json:"total_fees"`
	ConsecutiveStopLosses int     `json:"consecutive_stop_losses"`
	NeedsLLMPostmortem    bool    `json:"needs_llm_postmortem"`
	SummaryText           string  `json:"summary_text"`
	CreatedAt             int64   `json:"created_at"`
}

// EstimateTradeFee calculates realistic brokerage + market tax fees (including HK 0.1% stamp duty).
func EstimateTradeFee(mkt market.Market, side string, grossNotional float64) float64 {
	if grossNotional <= 0 {
		return 0
	}
	s := strings.ToUpper(strings.TrimSpace(side))
	switch mkt {
	case market.MarketHK:
		// 0.1% stamp duty + 0.03% brokerage/exchange/SFC levy
		return grossNotional * 0.0013
	case market.MarketCN:
		// Commission 0.025% both sides + 0.05% stamp duty on SELL only
		fee := grossNotional * 0.00025
		if s == "SELL" {
			fee += grossNotional * 0.0005
		}
		return fee
	case market.MarketUS:
		return math.Max(1.0, grossNotional*0.0004)
	case market.MarketCrypto:
		return grossNotional * 0.001
	default:
		return grossNotional * 0.001
	}
}

// ComputeEODSettlement computes daily account NAV & risk stats deterministically with 0 LLM tokens.
func (r *Repo) ComputeEODSettlement(ctx context.Context, in EODInput) (EODReport, error) {
	acc, err := r.GetAccount(ctx, in.AccountID)
	if err != nil {
		return EODReport{}, err
	}
	if acc == nil {
		return EODReport{}, fmt.Errorf("account %q not found", in.AccountID)
	}
	dateStr := strings.TrimSpace(in.ReportDate)
	if dateStr == "" {
		dateStr = time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).Format("2006-01-02")
	}

	prevEq := in.PrevEquity
	if prevEq <= 0 {
		prevEq = acc.Equity
	}
	dailyPnL := acc.Equity - prevEq
	dailyRet := 0.0
	if prevEq > 0 {
		dailyRet = dailyPnL / prevEq * 100.0
	}
	peak := math.Max(in.PeakEquity, math.Max(prevEq, acc.Equity))
	dd := 0.0
	if peak > 0 && acc.Equity < peak {
		dd = (peak - acc.Equity) / peak * 100.0
	}
	winRate := 0.0
	if total := in.Wins + in.Losses; total > 0 {
		winRate = float64(in.Wins) / float64(total) * 100.0
	}
	needsPostmortem := in.ConsecutiveStopLosses >= 3 || dailyRet <= -2.5
	summary := fmt.Sprintf("净值 %.2f %s (日盈亏 %+.2f / %+.2f%%)，最大回撤 %.2f%%，胜率 %.1f%%，费用 %.2f",
		acc.Equity, acc.BaseCurrency, dailyPnL, dailyRet, dd, winRate, in.TotalFees)
	if needsPostmortem {
		summary += " [触发异常复盘]"
	}

	now := time.Now().Unix()
	rep := EODReport{
		ReportDate:            dateStr,
		AccountID:             acc.AccountID,
		Equity:                acc.Equity,
		Cash:                  acc.Cash,
		DailyPnL:              dailyPnL,
		DailyReturnPct:        dailyRet,
		MaxDrawdownPct:        dd,
		WinRatePct:            winRate,
		TotalFees:             in.TotalFees,
		ConsecutiveStopLosses: in.ConsecutiveStopLosses,
		NeedsLLMPostmortem:    needsPostmortem,
		SummaryText:           summary,
		CreatedAt:             now,
	}

	pmInt := 0
	if needsPostmortem {
		pmInt = 1
	}
	r.st.LockWrite()
	defer r.st.UnlockWrite()
	_, err = r.st.WriteDB().ExecContext(ctx, `
		INSERT INTO q_eod_reports(
			report_date, account_id, equity, cash, daily_pnl, daily_return_pct,
			max_drawdown_pct, win_rate_pct, total_fees, consecutive_stop_losses,
			needs_llm_postmortem, summary_text, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(report_date, account_id) DO UPDATE SET
			equity=excluded.equity,
			cash=excluded.cash,
			daily_pnl=excluded.daily_pnl,
			daily_return_pct=excluded.daily_return_pct,
			max_drawdown_pct=excluded.max_drawdown_pct,
			win_rate_pct=excluded.win_rate_pct,
			total_fees=excluded.total_fees,
			consecutive_stop_losses=excluded.consecutive_stop_losses,
			needs_llm_postmortem=excluded.needs_llm_postmortem,
			summary_text=excluded.summary_text,
			created_at=excluded.created_at
	`, rep.ReportDate, rep.AccountID, rep.Equity, rep.Cash, rep.DailyPnL, rep.DailyReturnPct,
		rep.MaxDrawdownPct, rep.WinRatePct, rep.TotalFees, rep.ConsecutiveStopLosses, pmInt, rep.SummaryText, rep.CreatedAt)
	if err != nil {
		return EODReport{}, err
	}
	return rep, nil
}

// ListEODReports returns persisted zero-token EOD settlement reports newest-first.
func (r *Repo) ListEODReports(ctx context.Context, accountID string, limit int) ([]EODReport, error) {
	if limit <= 0 || limit > 180 {
		limit = 30
	}
	q := `
		SELECT report_date, account_id, equity, cash, daily_pnl, daily_return_pct,
		       max_drawdown_pct, win_rate_pct, total_fees, consecutive_stop_losses,
		       needs_llm_postmortem, summary_text, created_at
		FROM q_eod_reports
	`
	var args []any
	if strings.TrimSpace(accountID) != "" {
		q += ` WHERE account_id = ?`
		args = append(args, accountID)
	}
	q += ` ORDER BY report_date DESC, account_id ASC LIMIT ?`
	args = append(args, limit)

	rows, err := r.st.ReadDB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []EODReport{}
	for rows.Next() {
		var rep EODReport
		var pm int
		if err := rows.Scan(&rep.ReportDate, &rep.AccountID, &rep.Equity, &rep.Cash, &rep.DailyPnL, &rep.DailyReturnPct,
			&rep.MaxDrawdownPct, &rep.WinRatePct, &rep.TotalFees, &rep.ConsecutiveStopLosses, &pm, &rep.SummaryText, &rep.CreatedAt); err != nil {
			return nil, err
		}
		rep.NeedsLLMPostmortem = pm != 0
		out = append(out, rep)
	}
	return out, rows.Err()
}
