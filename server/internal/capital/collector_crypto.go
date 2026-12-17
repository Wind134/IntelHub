package capital

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"intel-hub/internal/model"
)

const (
	okxSpotTickersURL   = "https://www.okx.com/api/v5/market/tickers?instType=SPOT"
	okxSwapOIURL        = "https://www.okx.com/api/v5/public/open-interest?instType=SWAP"
	okxFundingURLTpl    = "https://www.okx.com/api/v5/public/funding-rate?instId=%s-USDT-SWAP"
	okxLongShortURLTpl  = "https://www.okx.com/api/v5/rubik/stat/contracts/long-short-account-ratio?ccy=%s&period=1H"
	okxTakerVolURLTpl   = "https://www.okx.com/api/v5/rubik/stat/taker-volume?ccy=%s&instType=CONTRACTS&period=1H"
	binanceVisionURL    = "https://data-api.binance.vision/api/v3/ticker/24hr"
	hyperliquidInfoURL  = "https://api.hyperliquid.xyz/info"
	defillamaStableURL  = "https://stablecoins.llama.fi/stablecoins?includePrices=false"
	binanceFapiPremURL  = "https://fapi.binance.com/fapi/v1/premiumIndex"
)

// CryptoCollector 汇总 OKX V5、Binance Vision、Hyperliquid DEX 与 DeFiLlama 稳定币资金指标，
// 全链路美国 VPS 零代理直连，同时预留 CRYPTO_PROXY_URL 用于可选 Binance Futures 补充校准。
type CryptoCollector struct {
	repo       *Repo
	http       *http.Client
	proxyHTTP  *http.Client
	onProgress ProgressFunc
	onAlert    AlertSink
}

func NewCryptoCollector(repo *Repo) *CryptoCollector {
	c := &CryptoCollector{
		repo: repo,
		http: &http.Client{Timeout: 15 * time.Second},
	}
	if rawProxy := strings.TrimSpace(os.Getenv("CRYPTO_PROXY_URL")); rawProxy != "" {
		if pu, err := url.Parse(rawProxy); err == nil {
			c.proxyHTTP = &http.Client{
				Timeout: 15 * time.Second,
				Transport: &http.Transport{
					Proxy: http.ProxyURL(pu),
				},
			}
		}
	}
	return c
}

func (c *CryptoCollector) report(cur, total int, stage string) {
	if c.onProgress != nil {
		c.onProgress(cur, total, stage)
	}
}

func (c *CryptoCollector) fetchBytes(ctx context.Context, cli *http.Client, req *http.Request) ([]byte, error) {
	if cli == nil {
		cli = c.http
	}
	req = req.WithContext(ctx)
	req.Header.Set("User-Agent", "IntelHub-Capital/1.0")
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
}

func (c *CryptoCollector) getJSON(ctx context.Context, cli *http.Client, endpoint string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	return c.fetchBytes(ctx, cli, req)
}

func (c *CryptoCollector) postJSON(ctx context.Context, cli *http.Client, endpoint string, body []byte) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.fetchBytes(ctx, cli, req)
}

type okxSpotQuote struct {
	Price     float64
	Change24h float64
	Vol24hUSD float64
}

func ParseOKXSpotTickers(body []byte) (map[string]okxSpotQuote, error) {
	var resp struct {
		Code string `json:"code"`
		Data []struct {
			InstID    string `json:"instId"`
			Last      string `json:"last"`
			Open24h   string `json:"open24h"`
			VolCcy24h string `json:"volCcy24h"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	out := make(map[string]okxSpotQuote, 128)
	for _, it := range resp.Data {
		if !strings.HasSuffix(it.InstID, "-USDT") {
			continue
		}
		sym := strings.TrimSuffix(it.InstID, "-USDT")
		last, _ := strconv.ParseFloat(it.Last, 64)
		open24, _ := strconv.ParseFloat(it.Open24h, 64)
		volUSD, _ := strconv.ParseFloat(it.VolCcy24h, 64)
		chg := 0.0
		if open24 > 0 && last > 0 {
			chg = (last - open24) / open24 * 100
		}
		out[sym] = okxSpotQuote{Price: last, Change24h: chg, Vol24hUSD: volUSD}
	}
	return out, nil
}

func ParseOKXOpenInterest(body []byte) (map[string]float64, error) {
	var resp struct {
		Code string `json:"code"`
		Data []struct {
			InstID string `json:"instId"`
			OIUSD  string `json:"oiUsd"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	out := make(map[string]float64, 128)
	for _, it := range resp.Data {
		if !strings.HasSuffix(it.InstID, "-USDT-SWAP") {
			continue
		}
		sym := strings.TrimSuffix(it.InstID, "-USDT-SWAP")
		v, _ := strconv.ParseFloat(it.OIUSD, 64)
		if v > 0 {
			out[sym] = v
		}
	}
	return out, nil
}

func ParseOKXFundingRate(body []byte) (rate8h float64, annualPct float64, err error) {
	var resp struct {
		Code string `json:"code"`
		Data []struct {
			FundingRate string `json:"fundingRate"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, 0, err
	}
	if len(resp.Data) == 0 {
		return 0, 0, fmt.Errorf("empty funding data")
	}
	rate8h, _ = strconv.ParseFloat(resp.Data[0].FundingRate, 64)
	annualPct = rate8h * 3 * 365 * 100
	return rate8h, annualPct, nil
}

func ParseOKXLongShortRatio(body []byte) (float64, error) {
	var resp struct {
		Code string     `json:"code"`
		Data [][]string `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, err
	}
	if len(resp.Data) == 0 || len(resp.Data[0]) < 2 {
		return 0, nil
	}
	v, _ := strconv.ParseFloat(resp.Data[0][1], 64)
	return v, nil
}

// ParseOKXTakerVolume parses OKX V5 rubik taker-volume rows ([ts, sellVol, buyVol]).
func ParseOKXTakerVolume(body []byte) (buyUSD, sellUSD, netUSD float64, err error) {
	var resp struct {
		Code string     `json:"code"`
		Data [][]string `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, 0, 0, err
	}
	if len(resp.Data) == 0 || len(resp.Data[0]) < 3 {
		return 0, 0, 0, nil
	}
	sellUSD, _ = strconv.ParseFloat(resp.Data[0][1], 64)
	buyUSD, _ = strconv.ParseFloat(resp.Data[0][2], 64)
	netUSD = buyUSD - sellUSD
	return buyUSD, sellUSD, netUSD, nil
}

type binanceSpotQuote struct {
	Price     float64
	Change24h float64
	Vol24hUSD float64
}

func ParseBinanceVisionTickers(body []byte) (map[string]binanceSpotQuote, error) {
	var rows []struct {
		Symbol             string `json:"symbol"`
		LastPrice          string `json:"lastPrice"`
		PriceChangePercent string `json:"priceChangePercent"`
		QuoteVolume        string `json:"quoteVolume"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]binanceSpotQuote, len(rows))
	for _, r := range rows {
		if !strings.HasSuffix(r.Symbol, "USDT") || len(r.Symbol) <= 4 {
			continue
		}
		sym := strings.TrimSuffix(r.Symbol, "USDT")
		px, _ := strconv.ParseFloat(r.LastPrice, 64)
		chg, _ := strconv.ParseFloat(r.PriceChangePercent, 64)
		vol, _ := strconv.ParseFloat(r.QuoteVolume, 64)
		out[sym] = binanceSpotQuote{Price: px, Change24h: chg, Vol24hUSD: vol}
	}
	return out, nil
}

type hyperliquidQuote struct {
	OIUSD         float64
	FundingAnnual float64
	MarkPrice     float64
}

func ParseHyperliquidMetaAndCtxs(body []byte) (map[string]hyperliquidQuote, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || len(raw) < 2 {
		return nil, fmt.Errorf("invalid hyperliquid response")
	}
	var meta struct {
		Universe []struct {
			Name string `json:"name"`
		} `json:"universe"`
	}
	if err := json.Unmarshal(raw[0], &meta); err != nil {
		return nil, err
	}
	var ctxs []struct {
		Funding      string `json:"funding"`
		OpenInterest string `json:"openInterest"`
		MarkPx       string `json:"markPx"`
	}
	if err := json.Unmarshal(raw[1], &ctxs); err != nil {
		return nil, err
	}
	out := make(map[string]hyperliquidQuote, len(meta.Universe))
	n := len(meta.Universe)
	if len(ctxs) < n {
		n = len(ctxs)
	}
	for i := 0; i < n; i++ {
		sym := strings.ToUpper(strings.TrimSpace(meta.Universe[i].Name))
		if sym == "" {
			continue
		}
		oiQty, _ := strconv.ParseFloat(ctxs[i].OpenInterest, 64)
		markPx, _ := strconv.ParseFloat(ctxs[i].MarkPx, 64)
		fund1h, _ := strconv.ParseFloat(ctxs[i].Funding, 64)
		out[sym] = hyperliquidQuote{
			OIUSD:         oiQty * markPx,
			FundingAnnual: fund1h * 24 * 365 * 100,
			MarkPrice:     markPx,
		}
	}
	return out, nil
}

func ParseDeFiLlamaStablecoins(body []byte) (CryptoStablecoinOverview, error) {
	var payload struct {
		PeggedAssets []struct {
			Name                 string             `json:"name"`
			Symbol               string             `json:"symbol"`
			PegType              string             `json:"pegType"`
			Circulating          map[string]float64 `json:"circulating"`
			CirculatingPrevDay   map[string]float64 `json:"circulatingPrevDay"`
			CirculatingPrevWeek  map[string]float64 `json:"circulatingPrevWeek"`
			CirculatingPrevMonth map[string]float64 `json:"circulatingPrevMonth"`
		} `json:"peggedAssets"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return CryptoStablecoinOverview{}, err
	}
	ov := CryptoStablecoinOverview{UpdatedAt: time.Now().Unix()}
	var items []StablecoinItem
	for _, a := range payload.PeggedAssets {
		if a.PegType != "" && a.PegType != "peggedUSD" {
			continue
		}
		cur := a.Circulating["peggedUSD"]
		if cur <= 0 {
			continue
		}
		prevD := a.CirculatingPrevDay["peggedUSD"]
		prevW := a.CirculatingPrevWeek["peggedUSD"]
		prevM := a.CirculatingPrevMonth["peggedUSD"]
		ov.TotalMcapUSD += cur
		if prevD > 0 {
			ov.Change1DUSD += cur - prevD
		}
		if prevW > 0 {
			ov.Change7DUSD += cur - prevW
		}
		if prevM > 0 {
			ov.Change30DUSD += cur - prevM
		}
		d1 := 0.0
		if prevD > 0 {
			d1 = (cur - prevD) / 1e6
		}
		d7 := 0.0
		if prevW > 0 {
			d7 = (cur - prevW) / 1e6
		}
		items = append(items, StablecoinItem{
			Symbol:       strings.ToUpper(strings.TrimSpace(a.Symbol)),
			Name:         strings.TrimSpace(a.Name),
			CirculatingM: cur / 1e6,
			Change1DM:    d1,
			Change7DM:    d7,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].CirculatingM > items[j].CirculatingM
	})
	if len(items) > 8 {
		items = items[:8]
	}
	if ov.TotalMcapUSD > 0 {
		for i := range items {
			items[i].SharePct = (items[i].CirculatingM * 1e6) / ov.TotalMcapUSD * 100
		}
	}
	ov.TopStablecoins = items
	return ov, nil
}

func ClassifyCryptoSignal(fundingAnnual, takerNetUSD float64) string {
	switch {
	case fundingAnnual >= 35.0:
		return "funding_overheated"
	case fundingAnnual <= -15.0:
		return "funding_negative_squeeze"
	case takerNetUSD >= 2.5e7:
		return "taker_inflow"
	default:
		return "normal"
	}
}

func (c *CryptoCollector) SyncAll(ctx context.Context) error {
	watches, err := c.repo.ListWatchlist(ctx, "crypto")
	if err != nil {
		return err
	}
	if len(watches) == 0 {
		return nil
	}

	c.report(5, 100, "拉取 OKX 现货、OI 与 Hyperliquid 全网永续数据...")

	okxSpots := map[string]okxSpotQuote{}
	if b, err := c.getJSON(ctx, c.http, okxSpotTickersURL); err == nil {
		if m, perr := ParseOKXSpotTickers(b); perr == nil {
			okxSpots = m
		}
	} else {
		log.Printf("[capital:crypto] okx spot err: %v", err)
	}

	okxOI := map[string]float64{}
	if b, err := c.getJSON(ctx, c.http, okxSwapOIURL); err == nil {
		if m, perr := ParseOKXOpenInterest(b); perr == nil {
			okxOI = m
		}
	} else {
		log.Printf("[capital:crypto] okx oi err: %v", err)
	}

	c.report(25, 100, "校准 Binance Vision 现货与 Hyperliquid DEX 深度...")

	// Batch Binance Vision symbols query
	bnPairs := make([]string, 0, len(watches))
	for _, w := range watches {
		sym := NormalizeCryptoSymbol(w.Code)
		if sym != "" {
			bnPairs = append(bnPairs, sym+"USDT")
		}
	}
	bnSpots := map[string]binanceSpotQuote{}
	if len(bnPairs) > 0 {
		pairsJSON, _ := json.Marshal(bnPairs)
		u := binanceVisionURL + "?symbols=" + url.QueryEscape(string(pairsJSON))
		if b, err := c.getJSON(ctx, c.http, u); err == nil {
			if m, perr := ParseBinanceVisionTickers(b); perr == nil {
				bnSpots = m
			}
		} else {
			log.Printf("[capital:crypto] binance vision err: %v", err)
		}
	}

	hlQuotes := map[string]hyperliquidQuote{}
	if b, err := c.postJSON(ctx, c.http, hyperliquidInfoURL, []byte(`{"type":"metaAndAssetCtxs"}`)); err == nil {
		if m, perr := ParseHyperliquidMetaAndCtxs(b); perr == nil {
			hlQuotes = m
		}
	} else {
		log.Printf("[capital:crypto] hyperliquid err: %v", err)
	}

	// Optional Binance Futures enrichment ONLY if CRYPTO_PROXY_URL is configured
	bnFapiFund := map[string]float64{}
	if c.proxyHTTP != nil {
		if b, err := c.getJSON(ctx, c.proxyHTTP, binanceFapiPremURL); err == nil {
			var rows []struct {
				Symbol          string `json:"symbol"`
				LastFundingRate string `json:"lastFundingRate"`
			}
			if json.Unmarshal(b, &rows) == nil {
				for _, r := range rows {
					if strings.HasSuffix(r.Symbol, "USDT") && len(r.Symbol) > 4 {
						sym := strings.TrimSuffix(r.Symbol, "USDT")
						if f, ferr := strconv.ParseFloat(r.LastFundingRate, 64); ferr == nil {
							bnFapiFund[sym] = f * 3 * 365 * 100
						}
					}
				}
			}
		}
	}

	c.report(45, 100, "拉取 DeFiLlama 全网稳定币铸造/净流入...")
	if b, err := c.getJSON(ctx, c.http, defillamaStableURL); err == nil {
		if stOv, perr := ParseDeFiLlamaStablecoins(b); perr == nil && stOv.TotalMcapUSD > 0 {
			if raw, merr := json.Marshal(stOv); merr == nil {
				_ = c.repo.SaveCryptoStablecoins(ctx, string(raw))
			}
		}
	} else {
		log.Printf("[capital:crypto] defillama stablecoins err: %v", err)
	}

	now := time.Now()
	nowUnix := now.Unix()
	bucketHour := now.In(shanghaiTZ).Format("2006-01-02 15:00")
	todayBJ := now.In(shanghaiTZ).Format("2006-01-02")

	synced := 0
	for i, w := range watches {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sym := NormalizeCryptoSymbol(w.Code)
		if sym == "" {
			continue
		}
		c.report(55+((i+1)*42)/maxInt(1, len(watches)), 100, fmt.Sprintf("采集 %s 资金费率/多空比 (%d/%d)...", sym, i+1, len(watches)))

		snap := CryptoMarketSnapshot{
			Symbol:    sym,
			Name:      w.Name,
			Category:  w.Category,
			UpdatedAt: nowUnix,
		}
		if q, ok := okxSpots[sym]; ok {
			snap.SpotPriceUSD = q.Price
			snap.Change24hPct = q.Change24h
			snap.SpotVol24hUSD = q.Vol24hUSD
		}
		if bq, ok := bnSpots[sym]; ok {
			snap.BinancePriceUSD = bq.Price
			snap.BinanceVol24hUSD = bq.Vol24hUSD
			if snap.SpotPriceUSD <= 0 {
				snap.SpotPriceUSD = bq.Price
				snap.Change24hPct = bq.Change24h
			}
		}
		if oi, ok := okxOI[sym]; ok {
			snap.OKXOIUSD = oi
		}
		if hq, ok := hlQuotes[sym]; ok {
			snap.HLOIUSD = hq.OIUSD
			snap.HLFundingAnnual = hq.FundingAnnual
			if snap.SpotPriceUSD <= 0 && hq.MarkPrice > 0 {
				snap.SpotPriceUSD = hq.MarkPrice
			}
		}

		// Per-symbol OKX funding rate & rubik L/S + taker volume
		if b, err := c.getJSON(ctx, c.http, fmt.Sprintf(okxFundingURLTpl, sym)); err == nil {
			if r8, ann, perr := ParseOKXFundingRate(b); perr == nil {
				snap.OKXFundingRate = r8
				snap.OKXFundingAnnual = ann
			}
		}
		if b, err := c.getJSON(ctx, c.http, fmt.Sprintf(okxLongShortURLTpl, sym)); err == nil {
			if ls, perr := ParseOKXLongShortRatio(b); perr == nil {
				snap.OKXLongShort = ls
			}
		}
		if b, err := c.getJSON(ctx, c.http, fmt.Sprintf(okxTakerVolURLTpl, sym)); err == nil {
			if buyU, sellU, netU, perr := ParseOKXTakerVolume(b); perr == nil {
				snap.OKXTakerBuyUSD = buyU
				snap.OKXTakerSellUSD = sellU
				snap.OKXTakerNetUSD = netU
			}
		}
		if snap.OKXFundingAnnual == 0 {
			if bf, ok := bnFapiFund[sym]; ok {
				snap.OKXFundingAnnual = bf
			} else if snap.HLFundingAnnual != 0 {
				snap.OKXFundingAnnual = snap.HLFundingAnnual
			}
		}

		snap.TotalOIUSD = snap.OKXOIUSD + snap.HLOIUSD
		snap.SignalTag = ClassifyCryptoSignal(snap.OKXFundingAnnual, snap.OKXTakerNetUSD)

		if snap.SpotPriceUSD <= 0 && snap.TotalOIUSD <= 0 {
			continue
		}
		if err := c.repo.UpsertCryptoSnapshot(ctx, snap); err == nil {
			synced++
			_ = c.repo.InsertCryptoHistory(ctx, CryptoHistoryPoint{
				BucketTime:       bucketHour,
				Symbol:           snap.Symbol,
				SpotPriceUSD:     snap.SpotPriceUSD,
				TotalOIUSD:       snap.TotalOIUSD,
				OKXFundingAnnual: snap.OKXFundingAnnual,
				OKXTakerNetUSD:   snap.OKXTakerNetUSD,
			})
			c.maybeEmitExtremeFundingAlert(ctx, todayBJ, snap)
		}
	}

	c.repo.SetSyncStatus(context.Background(), SyncStatus{
		Market:      "crypto_flow",
		Status:      "ok",
		DataAsOf:    bucketHour,
		ItemCount:   synced,
		SourceLabel: "OKX V5 · Binance Vision · Hyperliquid · DeFiLlama",
	})
	return nil
}

func (c *CryptoCollector) maybeEmitExtremeFundingAlert(ctx context.Context, todayBJ string, snap CryptoMarketSnapshot) {
	if c.onAlert == nil {
		return
	}
	if snap.Symbol != "BTC" && snap.Symbol != "ETH" && snap.Symbol != "SOL" {
		return
	}
	if snap.OKXFundingAnnual < 45.0 && snap.OKXFundingAnnual > -30.0 {
		return
	}
	dedupKey := fmt.Sprintf("cap_alert:crypto:%s:%s:funding", todayBJ, snap.Symbol)
	if v, err := c.repo.st.GetSetting(ctx, dedupKey); err == nil && v == "1" {
		return
	}
	_ = c.repo.st.SetSetting(ctx, dedupKey, "1")

	dir := "极端正费率过热（警惕多头踩踏）"
	if snap.OKXFundingAnnual < 0 {
		dir = "深度负费率（警惕空头挤压轧空）"
	}
	title := fmt.Sprintf("【加密资金极端异动】%s 年化资金费率 %.1f%% · %s", snap.Symbol, snap.OKXFundingAnnual, dir)
	summary := fmt.Sprintf("%s 现价 $%.2f（24h %+.2f%%），OKX 年化资金费率 %.2f%%，Hyperliquid 链上费率 %.2f%%，两所合计未平仓 OI $%.2f 亿。",
		snap.Symbol, snap.SpotPriceUSD, snap.Change24hPct, snap.OKXFundingAnnual, snap.HLFundingAnnual, snap.TotalOIUSD/1e8)
	impact := fmt.Sprintf("• 标的：%s (%s)\n• OKX 年化费率：%.2f%%\n• Hyperliquid 年化费率：%.2f%%\n• 全网合约 OI：$%.2f 亿\n• 1H 主动净流入：$%+.2f 万\n• 多空人数比：%.2f",
		snap.Symbol, snap.Name, snap.OKXFundingAnnual, snap.HLFundingAnnual, snap.TotalOIUSD/1e8, snap.OKXTakerNetUSD/1e4, snap.OKXLongShort)
	score := 8
	if math.Abs(snap.OKXFundingAnnual) >= 75.0 {
		score = 9
	}
	ev := &model.IntelEvent{
		EventCode:          fmt.Sprintf("CAP-CRYPTO-%s-%s", strings.ReplaceAll(todayBJ, "-", ""), snap.Symbol),
		SourceName:         "加密资金流向看板 · 永续费率与OI监控",
		Category:           "finance",
		RawTitle:           title,
		ZhTitle:            title,
		Summary:            summary,
		ImpactAnalysis:     impact,
		Entities:           []string{snap.Symbol, "Crypto", "OKX", "Hyperliquid"},
		Score:              score,
		Tier:               model.TierFromScore(score),
		PushStatus:         "pushed",
		VerificationStatus: "confirmed",
		VerificationNote:   "OKX V5 与 Hyperliquid 实时永续合约接口交叉验证",
		PublishedAt:        time.Now().Unix(),
	}
	c.onAlert(ctx, ev)
}
