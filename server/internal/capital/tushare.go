package capital

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const tushareEndpoint = "https://api.tushare.pro"

// TushareClient 封装 Tushare Pro 标准 HTTP JSON API（不落盘、不打印 Token）。
type TushareClient struct {
	token    string
	http     *http.Client
	endpoint string
}

func NewTushareClient(token string) *TushareClient {
	return &TushareClient{
		token:    strings.TrimSpace(token),
		http:     &http.Client{Timeout: 18 * time.Second},
		endpoint: tushareEndpoint,
	}
}

func (t *TushareClient) Enabled() bool {
	return t != nil && t.token != ""
}

type tushareResp struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		Fields []string `json:"fields"`
		Items  [][]any  `json:"items"`
	} `json:"data"`
}

func parseTushareTable(fields []string, items [][]any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, row := range items {
		m := make(map[string]any, len(fields))
		for i, f := range fields {
			if i < len(row) {
				m[f] = row[i]
			}
		}
		out = append(out, m)
	}
	return out
}

func (t *TushareClient) Query(ctx context.Context, apiName string, params map[string]string, fields string) ([]map[string]any, error) {
	if !t.Enabled() {
		return nil, fmt.Errorf("tushare token not configured")
	}
	body, _ := json.Marshal(map[string]any{
		"api_name": apiName,
		"token":    t.token,
		"params":   params,
		"fields":   fields,
	})
	endpoint := t.endpoint
	if endpoint == "" {
		endpoint = tushareEndpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "InformationHub/1.5")

	resp, err := t.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("tushare %s http %d", apiName, resp.StatusCode)
	}

	var tr tushareResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8*1024*1024)).Decode(&tr); err != nil {
		return nil, err
	}
	if tr.Code != 0 {
		return nil, fmt.Errorf("tushare %s code=%d msg=%s", apiName, tr.Code, tr.Msg)
	}
	return parseTushareTable(tr.Data.Fields, tr.Data.Items), nil
}

// QueryPaged pulls multi-page Tushare results safely up to 5 pages so full-market queries never truncate at 2000 rows.
func (t *TushareClient) QueryPaged(ctx context.Context, apiName string, params map[string]string, fields string, pageSize int) ([]map[string]any, error) {
	if pageSize <= 0 {
		pageSize = 2000
	}
	var all []map[string]any
	for page := 0; page < 5; page++ {
		p := make(map[string]string, len(params)+2)
		for k, v := range params {
			p[k] = v
		}
		p["limit"] = strconv.Itoa(pageSize)
		p["offset"] = strconv.Itoa(page * pageSize)
		rows, err := t.Query(ctx, apiName, p, fields)
		if err != nil {
			if len(all) > 0 {
				return all, nil
			}
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < pageSize {
			break
		}
	}
	return all, nil
}

// FetchFundShare 拉取单只沪深 ETF 指定区间的每日官方总份额（返回 YYYY-MM-DD -> 精确份数）。
func (t *TushareClient) FetchFundShare(ctx context.Context, tsCode, startDate, endDate string) (map[string]float64, error) {
	rows, err := t.Query(ctx, "fund_share", map[string]string{
		"ts_code":    tsCode,
		"start_date": toTSDate(startDate),
		"end_date":   toTSDate(endDate),
	}, "ts_code,trade_date,fd_share")
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		dt := fromTSDate(toStr(r["trade_date"]))
		shWan := toFloat(r["fd_share"])
		if dt != "" && shWan > 0 {
			out[dt] = shWan * 10000.0
		}
	}
	return out, nil
}

// FetchFundNAV 拉取单只 ETF 指定区间的官方单位净值（返回 YYYY-MM-DD -> 单位净值元）。
func (t *TushareClient) FetchFundNAV(ctx context.Context, tsCode, startDate, endDate string) (map[string]float64, error) {
	rows, err := t.Query(ctx, "fund_nav", map[string]string{
		"ts_code":    tsCode,
		"start_date": toTSDate(startDate),
		"end_date":   toTSDate(endDate),
	}, "ts_code,nav_date,unit_nav")
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		dt := fromTSDate(toStr(r["nav_date"]))
		nav := toFloat(r["unit_nav"])
		if dt != "" && nav > 0 {
			out[dt] = nav
		}
	}
	return out, nil
}

// FetchFundShareByDate 按交易日批量拉取全市场 ETF 份额（返回 ts_code -> 精确份数）。
func (t *TushareClient) FetchFundShareByDate(ctx context.Context, tradeDate string) (map[string]float64, error) {
	rows, err := t.QueryPaged(ctx, "fund_share", map[string]string{
		"trade_date": toTSDate(tradeDate),
	}, "ts_code,trade_date,fd_share", 2000)
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		tsCode := strings.ToUpper(strings.TrimSpace(toStr(r["ts_code"])))
		shWan := toFloat(r["fd_share"])
		if tsCode != "" && shWan > 0 {
			out[tsCode] = shWan * 10000.0
		}
	}
	return out, nil
}

// FetchFundNAVByDate 按净值日期批量拉取全市场场内 ETF 单位净值（返回 ts_code -> 单位净值元）。
func (t *TushareClient) FetchFundNAVByDate(ctx context.Context, navDate string) (map[string]float64, error) {
	rows, err := t.QueryPaged(ctx, "fund_nav", map[string]string{
		"nav_date": toTSDate(navDate),
		"market":   "E",
	}, "ts_code,nav_date,unit_nav", 2000)
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		tsCode := strings.ToUpper(strings.TrimSpace(toStr(r["ts_code"])))
		nav := toFloat(r["unit_nav"])
		if tsCode != "" && nav > 0 {
			out[tsCode] = nav
		}
	}
	return out, nil
}

func toTSCode(code, exchange string) string {
	ex := strings.ToUpper(strings.TrimSpace(exchange))
	if ex != "SH" && ex != "SZ" {
		if strings.HasPrefix(code, "5") {
			ex = "SH"
		} else {
			ex = "SZ"
		}
	}
	return strings.TrimSpace(code) + "." + ex
}

func toTSDate(iso string) string {
	return strings.ReplaceAll(strings.TrimSpace(iso), "-", "")
}

func fromTSDate(yyyymmdd string) string {
	s := strings.TrimSpace(yyyymmdd)
	if len(s) == 8 {
		return s[0:4] + "-" + s[4:6] + "-" + s[6:8]
	}
	return s
}

func toStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		s := strings.TrimSpace(x)
		if s == "" || s == "-" {
			return 0
		}
		f, _ := strconv.ParseFloat(s, 64)
		return f
	default:
		return 0
	}
}
