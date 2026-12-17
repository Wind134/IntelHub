package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

const (
	defaultNASDAQHaltURL   = "https://www.nasdaqtrader.com/rss.aspx?feed=tradehalts"
	defaultSECEFTSURL      = "https://efts.sec.gov/LATEST/search-index"
	defaultHKEXURL         = "https://www1.hkexnews.hk/ncms/json/eds/lcisehk1relsdc_1.json"
	defaultCNINFOURL       = "https://www.cninfo.com.cn/new/hisAnnouncement/query"
	defaultOKXAnnounceURL  = "https://www.okx.com/api/v5/support/announcements?page=1"
	defaultHNAlgoliaURL    = "https://hn.algolia.com/api/v1/search_by_date"
	defaultHFModelsURL     = "https://huggingface.co/api/models"
)

func hasDefaultFeedURL(feedType string) bool {
	switch feedType {
	case "nasdaq_halt", "sec_efts_8k", "sec_form4", "hkex_filings", "cninfo_filings", "okx_announcements", "polymarket_mover", "hn_velocity", "hf_models":
		return true
	}
	return false
}

// InvalidateStockWatchCache forces the next stock-specific collector poll to reload user_stock_watchlist.
func (p *FeedPoller) InvalidateStockWatchCache() {
	p.stockWatchMu.Lock()
	p.stockWatchAt = time.Time{}
	p.stockWatchMu.Unlock()
	p.hkWatchMu.Lock()
	p.hkWatchAt = time.Time{}
	p.hkWatchMu.Unlock()
}

func (p *FeedPoller) loadCustomStockWatch(ctx context.Context) (usSet, hkSet, cnSet map[string]bool) {
	if p == nil || p.store == nil || p.store.ReadDB() == nil {
		return nil, nil, nil
	}
	p.stockWatchMu.Lock()
	if !p.stockWatchAt.IsZero() && time.Since(p.stockWatchAt) < 2*time.Minute {
		us, hk, cn := p.stockWatchUS, p.stockWatchHK, p.stockWatchCN
		p.stockWatchMu.Unlock()
		return us, hk, cn
	}
	p.stockWatchMu.Unlock()

	items, err := p.store.ListStockWatchlist(ctx)
	if err != nil {
		return nil, nil, nil
	}
	us := make(map[string]bool)
	hk := make(map[string]bool)
	cn := make(map[string]bool)
	for _, it := range items {
		m, sym := model.NormalizeStockSymbol(it.Market, it.Symbol)
		if sym == "" {
			continue
		}
		switch m {
		case "us":
			us[sym] = true
		case "hk":
			hk[sym] = true
		case "cn":
			cn[sym] = true
		}
	}

	p.stockWatchMu.Lock()
	p.stockWatchUS = us
	p.stockWatchHK = hk
	p.stockWatchCN = cn
	p.stockWatchAt = time.Now()
	p.stockWatchMu.Unlock()
	return us, hk, cn
}

// =============================================================================
// 1. NASDAQ Real-Time Trading Halts (T1/T2/T3/T12/H4/H10/H11 only)
// =============================================================================

var nasdaqMajorHaltReasons = map[string]string{
	"T1":  "重大消息待发布停牌 (News Pending)",
	"T2":  "重大消息已发布停牌 (News Released)",
	"T3":  "重大消息停牌待复牌 (News & Resumption)",
	"T12": "交易所要求补充信息停牌",
	"H4":  "不合规监管停牌 (Non-Compliance)",
	"H10": "SEC 勒令暂停交易 (SEC Suspension)",
	"H11": "监管关切停牌 (Regulatory Concern)",
}

type nasdaqHaltRSS struct {
	Channel struct {
		Items []nasdaqHaltItem `xml:"item"`
	} `xml:"channel"`
}

type nasdaqHaltItem struct {
	Title               string `xml:"title"`
	HaltDate            string `xml:"HaltDate"`
	HaltTime            string `xml:"HaltTime"`
	IssueSymbol         string `xml:"IssueSymbol"`
	IssueName           string `xml:"IssueName"`
	Market              string `xml:"Market"`
	ReasonCode          string `xml:"ReasonCode"`
	ResumptionDate      string `xml:"ResumptionDate"`
	ResumptionQuoteTime string `xml:"ResumptionQuoteTime"`
	ResumptionTradeTime string `xml:"ResumptionTradeTime"`
}

func (p *FeedPoller) fetchNASDAQHalts(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	endpoint := strings.TrimSpace(feed.URL)
	if endpoint == "" {
		endpoint = defaultNASDAQHaltURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml, */*")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("nasdaq halt http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	usWatch, _, _ := p.loadCustomStockWatch(ctx)
	return parseNASDAQHaltsXMLWithWatch(body, feed, usWatch, time.Now())
}

func parseNASDAQHaltsXML(body []byte, feed config.FeedConfig, now time.Time) ([]model.RawItem, error) {
	return parseNASDAQHaltsXMLWithWatch(body, feed, nil, now)
}

func parseNASDAQHaltsXMLWithWatch(body []byte, feed config.FeedConfig, customWatch map[string]bool, now time.Time) ([]model.RawItem, error) {
	body = bytes.TrimPrefix(body, []byte{0xEF, 0xBB, 0xBF})
	var doc nasdaqHaltRSS
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("parse nasdaq halt xml: %w", err)
	}

	symbolFilter := customWatch
	if len(symbolFilter) == 0 {
		symbolFilter = buildUpperSet(feed.Symbols)
	}
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		nyLoc = time.FixedZone("EST", -5*3600)
	}

	cat := defaultCategory(feed.Category, "finance")
	out := make([]model.RawItem, 0, len(doc.Channel.Items))
	for _, it := range doc.Channel.Items {
		reason := strings.ToUpper(strings.TrimSpace(it.ReasonCode))
		reasonDesc, keep := nasdaqMajorHaltReasons[reason]
		if !keep {
			continue
		}
		sym := strings.ToUpper(strings.TrimSpace(it.IssueSymbol))
		if sym == "" {
			sym = strings.ToUpper(strings.TrimSpace(it.Title))
		}
		if sym == "" {
			continue
		}
		if len(symbolFilter) > 0 && !symbolFilter[sym] {
			continue
		}
		name := strings.TrimSpace(it.IssueName)
		haltDate := strings.TrimSpace(it.HaltDate)
		haltTime := strings.TrimSpace(it.HaltTime)
		pubTS := parseNASDAQTime(haltDate, haltTime, nyLoc, now.Unix())

		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("股票代码: %s (%s)\n交易所: %s\n停牌代码: %s — %s\n停牌时间(ET): %s %s",
			sym, name, strings.TrimSpace(it.Market), reason, reasonDesc, haltDate, haltTime))
		if rt := strings.TrimSpace(it.ResumptionTradeTime); rt != "" {
			sb.WriteString(fmt.Sprintf("\n预计复牌交易(ET): %s %s", strings.TrimSpace(it.ResumptionDate), rt))
		}

		haltKey := strings.NewReplacer("/", "", ":", "", ".", "").Replace(haltDate + "_" + haltTime)
		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "nasdaq_halt",
			SourceTier:       "primary",
			ExternalID:       fmt.Sprintf("nasdaq_halt:%s:%s:%s", sym, haltDate, haltTime),
			Title:            fmt.Sprintf("[NASDAQ停牌:%s] %s (%s) — %s", reason, sym, name, reasonDesc),
			Summary:          sb.String(),
			URL:              fmt.Sprintf("https://www.nasdaqtrader.com/trader.aspx?id=tradehalts&symbol=%s&halt=%s", url.QueryEscape(sym), url.QueryEscape(haltKey)),
			PublishedAt:      pubTS,
			CategoryHint:     cat,
			BypassRuleFilter: true,
		})
	}
	return out, nil
}

func parseNASDAQTime(dateStr, timeStr string, loc *time.Location, nowTS int64) int64 {
	raw := strings.TrimSpace(dateStr) + " " + strings.TrimSpace(timeStr)
	for _, layout := range []string{"01/02/2006 15:04:05.000", "01/02/2006 15:04:05", "01/02/2006 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return clampPublishedTS(t.Unix(), nowTS)
		}
	}
	return nowTS
}

// =============================================================================
// 2. SEC EDGAR EFTS Real-Time 8-K Material Filings
// =============================================================================

var secHighSignalItems = map[string]string{
	"1.01": "重大协议",
	"1.02": "重大协议终止",
	"1.03": "破产或接管",
	"2.01": "重大资产收购/处置",
	"2.02": "业绩与财务状况",
	"2.05": "重大重组/裁员成本",
	"2.06": "重大资产减值",
	"4.02": "财报不可依赖/重述",
	"5.02": "核心高管/董事变动",
	"8.01": "其他重大事件",
}

var defaultSECWatchSymbols = []string{
	// Mega-cap & AI/Cloud
	"AAPL", "MSFT", "NVDA", "GOOGL", "GOOG", "AMZN", "META", "TSLA", "ORCL", "PLTR", "CRM", "IBM", "NFLX", "UBER",
	// Semiconductors & Infra
	"TSM", "AVGO", "AMD", "ASML", "ARM", "INTC", "QCOM", "MU", "TXN", "AMAT", "LRCX", "KLAC", "SMCI", "ANET", "MRVL", "DELL", "VRT",
	// Finance & Macro Bellwethers
	"BRK-B", "BRK.B", "JPM", "GS", "MS", "BAC", "BLK", "V", "MA", "COIN", "HOOD", "MSTR",
	// Healthcare / Energy / Industrial Leaders
	"LLY", "UNH", "JNJ", "XOM", "CVX", "BA", "GE", "CAT", "WMT", "COST",
	// Major China ADRs
	"BABA", "PDD", "JD", "BIDU", "NTES", "NIO", "XPEV", "LI", "FUTU", "BILI", "TCOM",
}

var reSECTickerGroup = regexp.MustCompile(`\(([A-Z0-9.,\-\s]{1,60})\)`)

type secEFTSResponse struct {
	Hits struct {
		Hits []struct {
			ID     string `json:"_id"`
			Source struct {
				CIKs         []string `json:"ciks"`
				DisplayNames []string `json:"display_names"`
				Form         string   `json:"form"`
				ADSH         string   `json:"adsh"`
				FileDate     string   `json:"file_date"`
				FileDesc     string   `json:"file_description"`
				Items        []string `json:"items"`
			} `json:"_source"`
		} `json:"hits"`
	} `json:"hits"`
}

func (p *FeedPoller) fetchSECEFTS8K(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	base := strings.TrimSpace(feed.URL)
	if base == "" {
		base = defaultSECEFTSURL
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if q.Get("forms") == "" {
		q.Set("forms", "8-K")
	}
	if q.Get("dateRange") == "" {
		now := time.Now().UTC()
		q.Set("dateRange", "custom")
		q.Set("startdt", now.AddDate(0, 0, -1).Format("2006-01-02"))
		q.Set("enddt", now.Format("2006-01-02"))
	}
	if q.Get("size") == "" {
		q.Set("size", "60")
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sec efts http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	usWatch, _, _ := p.loadCustomStockWatch(ctx)
	return parseSECEFTS8KJSONWithWatch(body, feed, usWatch, time.Now())
}

func parseSECEFTS8KJSON(body []byte, feed config.FeedConfig, now time.Time) ([]model.RawItem, error) {
	return parseSECEFTS8KJSONWithWatch(body, feed, nil, now)
}

func parseSECEFTS8KJSONWithWatch(body []byte, feed config.FeedConfig, customWatch map[string]bool, now time.Time) ([]model.RawItem, error) {
	var payload secEFTSResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse sec efts json: %w", err)
	}

	watch := customWatch
	if len(watch) == 0 {
		watch = buildUpperSet(defaultSECWatchSymbols)
		for _, s := range feed.Symbols {
			if t := strings.ToUpper(strings.TrimSpace(s)); t != "" {
				watch[t] = true
			}
		}
	}

	cat := defaultCategory(feed.Category, "finance")
	out := make([]model.RawItem, 0, 16)
	for _, h := range payload.Hits.Hits {
		src := h.Source
		if len(src.DisplayNames) == 0 || len(src.Items) == 0 {
			continue
		}
		matchedTicker := matchSECTicker(src.DisplayNames, watch)
		if matchedTicker == "" {
			continue
		}
		var itemLabels []string
		for _, code := range src.Items {
			code = strings.TrimSpace(code)
			if desc, ok := secHighSignalItems[code]; ok {
				itemLabels = append(itemLabels, fmt.Sprintf("Item %s(%s)", code, desc))
			}
		}
		if len(itemLabels) == 0 {
			continue
		}

		companyName := cleanSECDisplayName(src.DisplayNames[0])
		filingURL := buildSECFilingURL(h.ID, src.CIKs, src.ADSH)
		extID := strings.TrimSpace(src.ADSH)
		if extID == "" {
			extID = strings.TrimSpace(h.ID)
		}
		pubTS := now.Unix()
		if t, err := time.Parse("2006-01-02", strings.TrimSpace(src.FileDate)); err == nil {
			// File date has no clock time; preserve recent date without backdating today's filings behind old items.
			if now.UTC().Format("2006-01-02") != strings.TrimSpace(src.FileDate) {
				pubTS = clampPublishedTS(t.Add(16*time.Hour).Unix(), now.Unix())
			}
		}

		summary := fmt.Sprintf("公司: %s (%s)\n表单: %s | 申报日期: %s\n核心披露条款: %s\n档案编号: %s",
			companyName, matchedTicker, src.Form, src.FileDate, strings.Join(itemLabels, "、"), src.ADSH)

		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "sec_efts_8k",
			SourceTier:       "primary",
			ExternalID:       "sec8k:" + extID,
			Title:            fmt.Sprintf("[SEC %s] %s (%s) 提交重大事件披露: %s", src.Form, matchedTicker, companyName, strings.Join(itemLabels, " / ")),
			Summary:          summary,
			URL:              filingURL,
			PublishedAt:      pubTS,
			CategoryHint:     cat,
			BypassRuleFilter: true,
		})
	}
	return out, nil
}

func matchSECTicker(displayNames []string, watch map[string]bool) string {
	for _, dn := range displayNames {
		for _, m := range reSECTickerGroup.FindAllStringSubmatch(dn, -1) {
			if len(m) < 2 {
				continue
			}
			group := strings.TrimSpace(m[1])
			if strings.HasPrefix(group, "CIK ") {
				continue
			}
			for _, tok := range strings.Split(group, ",") {
				t := strings.ToUpper(strings.TrimSpace(tok))
				if watch[t] {
					return t
				}
			}
		}
	}
	return ""
}

func cleanSECDisplayName(dn string) string {
	if idx := strings.Index(dn, "("); idx > 0 {
		return strings.TrimSpace(dn[:idx])
	}
	return strings.TrimSpace(dn)
}

func buildSECFilingURL(hitID string, ciks []string, adsh string) string {
	cik := ""
	if len(ciks) > 0 {
		cik = strings.TrimLeft(strings.TrimSpace(ciks[0]), "0")
	}
	docName := ""
	if _, after, ok := strings.Cut(hitID, ":"); ok {
		docName = strings.TrimSpace(after)
	}
	adshClean := strings.ReplaceAll(strings.TrimSpace(adsh), "-", "")
	if cik != "" && adshClean != "" && docName != "" {
		return fmt.Sprintf("https://www.sec.gov/Archives/edgar/data/%s/%s/%s", cik, adshClean, docName)
	}
	if cik != "" {
		return fmt.Sprintf("https://www.sec.gov/cgi-bin/browse-edgar?action=getcompany&CIK=%s&type=8-K", cik)
	}
	return "https://www.sec.gov/edgar/search/"
}

// =============================================================================
// 2B. SEC EDGAR EFTS Form 4 Insider Filings
// =============================================================================

func (p *FeedPoller) fetchSECForm4(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	base := strings.TrimSpace(feed.URL)
	if base == "" {
		base = defaultSECEFTSURL
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("forms", "4")
	if q.Get("dateRange") == "" {
		now := time.Now().UTC()
		q.Set("dateRange", "custom")
		q.Set("startdt", now.AddDate(0, 0, -1).Format("2006-01-02"))
		q.Set("enddt", now.Format("2006-01-02"))
	}
	if q.Get("size") == "" {
		q.Set("size", "60")
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("sec form4 efts http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	usWatch, _, _ := p.loadCustomStockWatch(ctx)
	return parseSECForm4JSONWithWatch(body, feed, usWatch, time.Now())
}

func parseSECForm4JSONWithWatch(body []byte, feed config.FeedConfig, customWatch map[string]bool, now time.Time) ([]model.RawItem, error) {
	var payload secEFTSResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse sec form4 json: %w", err)
	}

	watch := customWatch
	if len(watch) == 0 {
		watch = buildUpperSet(defaultSECWatchSymbols)
		for _, s := range feed.Symbols {
			if t := strings.ToUpper(strings.TrimSpace(s)); t != "" {
				watch[t] = true
			}
		}
	}

	cat := defaultCategory(feed.Category, "finance")
	out := make([]model.RawItem, 0, 12)
	for _, h := range payload.Hits.Hits {
		src := h.Source
		if len(src.DisplayNames) == 0 {
			continue
		}
		matchedTicker := matchSECTicker(src.DisplayNames, watch)
		if matchedTicker == "" {
			continue
		}

		// Form 4 DisplayNames contains both reporting person(s) and issuer (with ticker).
		issuerName := ""
		var reporters []string
		for _, dn := range src.DisplayNames {
			cleaned := cleanSECDisplayName(dn)
			if strings.Contains(dn, "("+matchedTicker+")") {
				if issuerName == "" {
					issuerName = cleaned
				}
			} else if cleaned != "" {
				reporters = append(reporters, cleaned)
			}
		}
		if issuerName == "" {
			issuerName = cleanSECDisplayName(src.DisplayNames[0])
		}
		reporterSummary := "核心内部人"
		if len(reporters) > 0 {
			reporterSummary = strings.Join(reporters, " / ")
		}

		filingURL := buildSECFilingURL(h.ID, src.CIKs, src.ADSH)
		extID := strings.TrimSpace(src.ADSH)
		if extID == "" {
			extID = strings.TrimSpace(h.ID)
		}
		pubTS := now.Unix()
		if t, err := time.Parse("2006-01-02", strings.TrimSpace(src.FileDate)); err == nil {
			if now.UTC().Format("2006-01-02") != strings.TrimSpace(src.FileDate) {
				pubTS = clampPublishedTS(t.Add(16*time.Hour).Unix(), now.Unix())
			}
		}

		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "sec_form4",
			SourceTier:       "primary",
			ExternalID:       "secf4:" + extID,
			Title:            fmt.Sprintf("[SEC Form 4 内幕交易] %s (%s) 高管/大股东申报股份变动: %s", matchedTicker, issuerName, reporterSummary),
			Summary:          fmt.Sprintf("公司: %s (%s)\n申报人: %s\n表单: Form %s | 申报日期: %s\n档案编号: %s", issuerName, matchedTicker, reporterSummary, src.Form, src.FileDate, src.ADSH),
			URL:              filingURL,
			PublishedAt:      pubTS,
			CategoryHint:     cat,
			BypassRuleFilter: true,
		})
	}
	return out, nil
}

// =============================================================================
// 3. HKEXnews Live Filings (Synced with Capital Flow hk_stock watchlist)
// =============================================================================

var defaultHKWatchCodes = []string{
	"00700", "09988", "03690", "01810", "00981", "01211", "00883", "00941",
	"00388", "01299", "02318", "00005", "09618", "01024", "09999", "09888",
	"02015", "09868", "00175", "09992", "02269", "06160", "09626",
}

var hkexNoiseKeywords = []string{
	"月報表", "月报表", "翌日披露報表", "翌日披露报表",
	"委任代表表格", "代表委任表格", "股東特別大會通告", "股东特别大会通告",
	"股東週年大會通告", "股东周年大会通告", "會議通告", "会议通告",
	"憲章文件", "宪章文件", "董事名單", "董事名单", "致登記股東", "致登记股东",
	"致非登記股東", "致非登记股东", "選擇語言", "选择语言", "展示文件",
	"股份發行人的證券變動", "股份发行人的证券变动", "發行人有關", "发行人有关",
	"回條", "回条", "通函", "補充通函", "补充通函",
}

var hkexHighSignalKeywords = []string{
	"盈利警告", "盈警", "盈利預喜", "盈利预喜", "盈喜", "正面盈利預告", "正面盈利预告",
	"業績公告", "业绩公告", "中期業績", "中期业绩", "全年業績", "全年业绩", "季度業績", "季度业绩",
	"停牌", "短暫停牌", "短暂停牌", "復牌", "复牌", "內幕消息", "内幕消息",
	"非常重大收購", "非常重大收购", "非常重大出售", "主要交易", "須予披露交易", "须予披露交易",
	"私有化", "全面要約", "全面要约", "配售", "供股", "回購", "回购", "派息", "特別股息", "特别股息",
	"發行可換股債券", "发行可换股债券", "董事辭任", "董事辞任", "行政總裁", "行政总裁", "主席變更", "主席变更",
	"建議分拆", "建议分拆", "戰略合作", "战略合作", "澄清公告",
}

type hkexFeedResponse struct {
	NewsInfoLst []struct {
		NewsID  int64  `json:"newsId"`
		LTxt    string `json:"lTxt"`
		Title   string `json:"title"`
		WebPath string `json:"webPath"`
		RelTime string `json:"relTime"`
		Stock   []struct {
			SC string `json:"sc"`
			SN string `json:"sn"`
		} `json:"stock"`
	} `json:"newsInfoLst"`
}

func (p *FeedPoller) loadHKWatchCodes(ctx context.Context, feedSymbols []string) map[string]bool {
	_, customHK, _ := p.loadCustomStockWatch(ctx)
	if len(customHK) > 0 {
		return customHK
	}

	codes := make(map[string]bool, len(defaultHKWatchCodes)+len(feedSymbols)+32)
	for _, c := range defaultHKWatchCodes {
		codes[padHKStockCode(c)] = true
	}
	for _, c := range feedSymbols {
		if norm := padHKStockCode(c); norm != "" {
			codes[norm] = true
		}
	}

	p.hkWatchMu.Lock()
	cached := p.hkWatchCache
	fresh := cached != nil && time.Since(p.hkWatchAt) < 5*time.Minute
	p.hkWatchMu.Unlock()

	if !fresh && p.store != nil && p.store.ReadDB() != nil {
		dbCodes := make(map[string]bool)
		rows, err := p.store.ReadDB().QueryContext(ctx, `SELECT code FROM cap_watchlist WHERE market = 'hk_stock' AND enabled = 1`)
		if err == nil {
			for rows.Next() {
				var code string
				if rows.Scan(&code) == nil {
					if norm := padHKStockCode(code); norm != "" {
						dbCodes[norm] = true
					}
				}
			}
			_ = rows.Close()
			p.hkWatchMu.Lock()
			p.hkWatchCache = dbCodes
			p.hkWatchAt = time.Now()
			p.hkWatchMu.Unlock()
			cached = dbCodes
		}
	}
	for c := range cached {
		codes[c] = true
	}
	return codes
}

func padHKStockCode(code string) string {
	c := strings.TrimSpace(code)
	c = strings.TrimSuffix(strings.ToUpper(c), ".HK")
	if c == "" {
		return ""
	}
	for len(c) < 5 {
		c = "0" + c
	}
	return c
}

func (p *FeedPoller) fetchHKEXFilings(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	endpoint := strings.TrimSpace(feed.URL)
	if endpoint == "" {
		endpoint = defaultHKEXURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hkexnews http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	watch := p.loadHKWatchCodes(ctx, feed.Symbols)
	return parseHKEXFilingsJSON(body, feed, watch, time.Now())
}

func parseHKEXFilingsJSON(body []byte, feed config.FeedConfig, watch map[string]bool, now time.Time) ([]model.RawItem, error) {
	var payload hkexFeedResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse hkexnews json: %w", err)
	}

	hkLoc := time.FixedZone("Asia/Hong_Kong", 8*3600)
	cat := defaultCategory(feed.Category, "finance")
	out := make([]model.RawItem, 0, 16)
	for _, it := range payload.NewsInfoLst {
		if len(it.Stock) == 0 || it.NewsID == 0 {
			continue
		}
		var matchedCode, matchedName string
		for _, st := range it.Stock {
			code := padHKStockCode(st.SC)
			if watch[code] {
				matchedCode = code
				matchedName = strings.TrimSpace(st.SN)
				break
			}
		}
		if matchedCode == "" {
			continue
		}
		combined := strings.TrimSpace(it.LTxt + " " + it.Title)
		if containsAny(combined, hkexNoiseKeywords) {
			continue
		}
		if !containsAny(combined, hkexHighSignalKeywords) {
			continue
		}

		pubTS := now.Unix()
		if t, err := time.ParseInLocation("02/01/2006 15:04", strings.TrimSpace(it.RelTime), hkLoc); err == nil {
			pubTS = clampPublishedTS(t.Unix(), now.Unix())
		}
		link := strings.TrimSpace(it.WebPath)
		if strings.HasPrefix(link, "/") {
			link = "https://www1.hkexnews.hk" + link
		}
		if link == "" {
			link = fmt.Sprintf("https://www1.hkexnews.hk/search/titlesearch.xhtml?lang=zh&newsId=%d", it.NewsID)
		}

		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "hkex_filings",
			SourceTier:       "primary",
			ExternalID:       fmt.Sprintf("hkex:%d", it.NewsID),
			Title:            fmt.Sprintf("[港交所] %s(%s.HK) %s", matchedName, matchedCode, strings.TrimSpace(it.Title)),
			Summary:          fmt.Sprintf("标的: %s (%s.HK)\n分类: %s\n发布时间: %s\n标题: %s", matchedName, matchedCode, strings.TrimSpace(it.LTxt), strings.TrimSpace(it.RelTime), strings.TrimSpace(it.Title)),
			URL:              link,
			PublishedAt:      pubTS,
			CategoryHint:     cat,
			BypassRuleFilter: true,
			TraditionalZh:    true,
		})
	}
	return out, nil
}

// =============================================================================
// 4. CNINFO A-Share Statutory Material Disclosures
// =============================================================================

var cninfoNoiseKeywords = []string{
	"独立董事", "股东大会", "法律意见书", "核查意见", "理财", "闲置募集资金",
	"财务审计机构", "会计师事务所", "日常关联交易", "对外担保", "担保进展",
	"董监高", "董事、监事", "监事会决议", "董事会决议", "风险评估报告",
	"可转债转股结果", "赎回结果", "付息公告", "权益分派实施", "简式权益变动",
	"投资者关系活动记录表", "估值提升计划", "募集资金存放", "减持时间过半",
}

var cninfoHighSignalKeywords = []string{
	"业绩预告", "业绩快报", "扭亏为盈", "大幅上升", "大幅下降", "预计盈利", "预计亏损",
	"重大合同", "中标", "重大资产重组", "发行股份购买资产", "收购", "要约收购",
	"停牌", "复牌", "立案调查", "立案告知书", "行政处罚", "回购股份方案", "以集中竞价交易方式回购",
	"控制权变更", "实际控制人变更", "退市风险警示", "重大战略合作", "董事长辞职", "总经理辞职",
}

type cninfoResponse struct {
	Announcements []struct {
		SecCode           string `json:"secCode"`
		SecName           string `json:"secName"`
		AnnouncementID    string `json:"announcementId"`
		AnnouncementTitle string `json:"announcementTitle"`
		AnnouncementTime  int64  `json:"announcementTime"`
		AdjunctURL        string `json:"adjunctUrl"`
		PageColumn        string `json:"pageColumn"`
	} `json:"announcements"`
}

func (p *FeedPoller) fetchCNINFOFilings(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	endpoint := strings.TrimSpace(feed.URL)
	if endpoint == "" {
		endpoint = defaultCNINFOURL
	}
	form := url.Values{}
	form.Set("pageNum", "1")
	form.Set("pageSize", "50")
	form.Set("column", "szse")
	form.Set("tabName", "fulltext")
	form.Set("category", "")
	form.Set("sortName", "time")
	form.Set("sortType", "desc")
	form.Set("isHLtitle", "false")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", "https://www.cninfo.com.cn/new/commonUrl/pageOfSearch?url=disclosure/list/search")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("cninfo http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	_, _, cnWatch := p.loadCustomStockWatch(ctx)
	return parseCNINFOJSONWithWatch(body, feed, cnWatch, time.Now())
}

func parseCNINFOJSON(body []byte, feed config.FeedConfig, now time.Time) ([]model.RawItem, error) {
	return parseCNINFOJSONWithWatch(body, feed, nil, now)
}

func parseCNINFOJSONWithWatch(body []byte, feed config.FeedConfig, customWatch map[string]bool, now time.Time) ([]model.RawItem, error) {
	var payload cninfoResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse cninfo json: %w", err)
	}

	watch := customWatch
	if len(watch) == 0 {
		watch = buildUpperSet(feed.Symbols)
	}
	cat := defaultCategory(feed.Category, "finance")
	out := make([]model.RawItem, 0, 16)
	for _, a := range payload.Announcements {
		id := strings.TrimSpace(a.AnnouncementID)
		code := strings.TrimSpace(a.SecCode)
		name := strings.TrimSpace(a.SecName)
		title := strings.TrimSpace(a.AnnouncementTitle)
		if id == "" || title == "" {
			continue
		}
		// Skip ST / delisting penny-stock noise unless explicitly watched.
		if len(watch) > 0 {
			if !watch[strings.ToUpper(code)] {
				continue
			}
		} else if strings.Contains(strings.ToUpper(name), "ST") {
			continue
		}
		if containsAny(title, cninfoNoiseKeywords) {
			continue
		}
		if !containsAny(title, cninfoHighSignalKeywords) {
			continue
		}

		pubTS := now.Unix()
		if a.AnnouncementTime > 0 {
			pubTS = clampPublishedTS(a.AnnouncementTime/1000, now.Unix())
		}
		// Avoid surfacing ancient archive announcements if CNINFO sort falls back.
		if now.Unix()-pubTS > 48*3600 {
			continue
		}

		link := strings.TrimSpace(a.AdjunctURL)
		if link != "" && !strings.HasPrefix(link, "http") {
			link = "https://static.cninfo.com.cn/" + strings.TrimLeft(link, "/")
		}
		if link == "" {
			link = fmt.Sprintf("https://www.cninfo.com.cn/new/disclosure/detail?stockCode=%s&announcementId=%s", url.QueryEscape(code), url.QueryEscape(id))
		}

		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "cninfo_filings",
			SourceTier:       "primary",
			ExternalID:       "cninfo:" + id,
			Title:            fmt.Sprintf("[巨潮公告] %s(%s) %s", name, code, title),
			Summary:          fmt.Sprintf("A股标的: %s (%s | %s)\n法定披露标题: %s", name, code, strings.TrimSpace(a.PageColumn), title),
			URL:              link,
			PublishedAt:      pubTS,
			CategoryHint:     cat,
			BypassRuleFilter: true,
		})
	}
	return out, nil
}

// =============================================================================
// 5. Hacker News Velocity Breakout Radar (Algolia API)
// =============================================================================

type hnAlgoliaResponse struct {
	Hits []struct {
		ObjectID    string `json:"objectID"`
		Title       string `json:"title"`
		URL         string `json:"url"`
		Author      string `json:"author"`
		Points      int    `json:"points"`
		NumComments int    `json:"num_comments"`
		CreatedAtI  int64  `json:"created_at_i"`
	} `json:"hits"`
}

func (p *FeedPoller) fetchHNVelocity(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	base := strings.TrimSpace(feed.URL)
	if base == "" {
		base = defaultHNAlgoliaURL
	}
	windowMin := feed.WindowMin
	if windowMin <= 0 {
		windowMin = 45
	}
	minPoints := feed.MinPoints
	if minPoints <= 0 {
		minPoints = 40
	}
	minComments := feed.MinComments
	if minComments <= 0 {
		minComments = 25
	}
	queryFloor := minPoints
	if queryFloor > 20 {
		queryFloor = 20
	}

	now := time.Now()
	cutoff := now.Add(-time.Duration(windowMin) * time.Minute).Unix()
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("tags", "story")
	q.Set("numericFilters", fmt.Sprintf("created_at_i>%d,points>=%d", cutoff, queryFloor))
	q.Set("hitsPerPage", "25")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hn algolia http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	return parseHNVelocityJSON(body, feed, minPoints, minComments, windowMin, now)
}

func parseHNVelocityJSON(body []byte, feed config.FeedConfig, minPoints, minComments, windowMin int, now time.Time) ([]model.RawItem, error) {
	var payload hnAlgoliaResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse hn algolia json: %w", err)
	}
	cat := defaultCategory(feed.Category, "ai")
	out := make([]model.RawItem, 0, len(payload.Hits))
	for _, h := range payload.Hits {
		if h.ObjectID == "" || strings.TrimSpace(h.Title) == "" {
			continue
		}
		if h.Points < minPoints && h.NumComments < minComments {
			continue
		}
		ageMin := int(now.Unix()-h.CreatedAtI) / 60
		if ageMin < 1 {
			ageMin = 1
		}
		if windowMin > 0 && ageMin > windowMin+5 {
			continue
		}
		link := strings.TrimSpace(h.URL)
		hnThread := "https://news.ycombinator.com/item?id=" + h.ObjectID
		if link == "" {
			link = hnThread
		}

		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "hn_velocity",
			SourceTier:       feedSourceTier(feed),
			ExternalID:       "hn:" + h.ObjectID,
			Title:            strings.TrimSpace(h.Title),
			Summary:          fmt.Sprintf("Hacker News 极速爆发帖：发布 %d 分钟即获 %d points、%d 条评论（作者: %s）。讨论页: %s", ageMin, h.Points, h.NumComments, h.Author, hnThread),
			URL:              link,
			PublishedAt:      clampPublishedTS(h.CreatedAtI, now.Unix()),
			CategoryHint:     cat,
			BypassRuleFilter: true,
		})
	}
	return out, nil
}

// =============================================================================
// 6. HuggingFace Frontier Lab New Model Drops
// =============================================================================

var defaultHFOrgs = []string{
	"deepseek-ai", "Qwen", "meta-llama", "mistralai", "openai",
	"google", "nvidia", "moonshotai", "zai-org", "MiniMaxAI",
}

var hfIgnoreModelTokens = []string{
	"gguf", "awq", "gptq", "exl2", "mlx", "fp4-test", "draft", "test-", "-test", "debug", "dummy", "sandbox",
}

type hfModelEntry struct {
	ID          string   `json:"id"`
	ModelID     string   `json:"modelId"`
	PipelineTag string   `json:"pipeline_tag"`
	LibraryName string   `json:"library_name"`
	CreatedAt   string   `json:"createdAt"`
	Likes       int      `json:"likes"`
	Private     bool     `json:"private"`
	Tags        []string `json:"tags"`
}

func (p *FeedPoller) fetchHFModels(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	base := strings.TrimSpace(feed.URL)
	if base == "" {
		base = defaultHFModelsURL
	}
	orgs := feed.Symbols
	if len(orgs) == 0 {
		orgs = defaultHFOrgs
	}

	now := time.Now()
	var all []model.RawItem
	var firstErr error
	okCount := 0
	for _, org := range orgs {
		org = strings.TrimSpace(org)
		if org == "" {
			continue
		}
		u, err := url.Parse(base)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("author", org)
		q.Set("sort", "createdAt")
		q.Set("direction", "-1")
		q.Set("limit", "3")
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
		req.Header.Set("Accept", "application/json")

		resp, err := p.httpClient.Do(req)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			if firstErr == nil {
				firstErr = fmt.Errorf("hf %s http %d", org, resp.StatusCode)
			}
			continue
		}
		if rerr != nil {
			if firstErr == nil {
				firstErr = rerr
			}
			continue
		}
		okCount++
		items, perr := parseHFModelsJSON(body, feed, org, now)
		if perr != nil {
			if firstErr == nil {
				firstErr = perr
			}
			continue
		}
		all = append(all, items...)
	}
	if okCount == 0 && firstErr != nil {
		return nil, firstErr
	}
	return all, nil
}

func parseHFModelsJSON(body []byte, feed config.FeedConfig, org string, now time.Time) ([]model.RawItem, error) {
	var entries []hfModelEntry
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, fmt.Errorf("parse hf models json: %w", err)
	}
	cat := defaultCategory(feed.Category, "ai")
	out := make([]model.RawItem, 0, len(entries))
	for _, m := range entries {
		if m.Private {
			continue
		}
		id := strings.TrimSpace(m.ID)
		if id == "" {
			id = strings.TrimSpace(m.ModelID)
		}
		if id == "" {
			continue
		}
		lowerID := strings.ToLower(id)
		if containsAny(lowerID, hfIgnoreModelTokens) {
			continue
		}
		pubTS := now.Unix()
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(m.CreatedAt)); err == nil {
			if now.Sub(t) > 72*time.Hour {
				continue
			}
			pubTS = clampPublishedTS(t.Unix(), now.Unix())
		}

		pipelineDesc := strings.TrimSpace(m.PipelineTag)
		if pipelineDesc == "" {
			pipelineDesc = "foundation-model"
		}
		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "hf_models",
			SourceTier:       "primary",
			ExternalID:       "hf:" + id,
			Title:            fmt.Sprintf("[HuggingFace 新权重] %s 上架 %s", org, id),
			Summary:          fmt.Sprintf("前沿机构 %s 在 HuggingFace 官方仓库发布新模型权重: %s\n任务类型: %s | 框架: %s | 点赞: %d | 创建时间: %s", org, id, pipelineDesc, m.LibraryName, m.Likes, m.CreatedAt),
			URL:              "https://huggingface.co/" + id,
			PublishedAt:      pubTS,
			CategoryHint:     cat,
			BypassRuleFilter: true,
		})
	}
	return out, nil
}

// =============================================================================
// 7. OKX Official Exchange Announcements (New Listings / Delistings / Margin)
// =============================================================================

type okxAnnounceResponse struct {
	Code string `json:"code"`
	Data []struct {
		Details []struct {
			AnnType string `json:"annType"`
			Title   string `json:"title"`
			URL     string `json:"url"`
			PTime   string `json:"pTime"`
		} `json:"details"`
	} `json:"data"`
}

var okxHighSignalKeywords = []string{
	"list", "delist", "perpetual", "futures", "jumpstart", "margin",
	"launch", "suspend", "resume", "上线", "下线", "永续合约", "暂停",
}

func (p *FeedPoller) fetchOKXAnnouncements(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	endpoint := strings.TrimSpace(feed.URL)
	if endpoint == "" {
		endpoint = defaultOKXAnnounceURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("okx announcements http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	return parseOKXAnnouncementsJSON(body, feed, time.Now())
}

func parseOKXAnnouncementsJSON(body []byte, feed config.FeedConfig, now time.Time) ([]model.RawItem, error) {
	var payload okxAnnounceResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse okx announcements json: %w", err)
	}
	if payload.Code != "" && payload.Code != "0" {
		return nil, fmt.Errorf("okx api code=%s", payload.Code)
	}

	cat := defaultCategory(feed.Category, "finance")
	var out []model.RawItem
	for _, page := range payload.Data {
		for _, it := range page.Details {
			title := strings.TrimSpace(it.Title)
			link := strings.TrimSpace(it.URL)
			annType := strings.ToLower(strings.TrimSpace(it.AnnType))
			if title == "" || link == "" {
				continue
			}
			highSignalType := annType == "announcements-new-listings" ||
				annType == "announcements-delistings" ||
				annType == "announcements-jumpstart" ||
				annType == "announcements-trading-updates"
			if !highSignalType && !containsAny(strings.ToLower(title), okxHighSignalKeywords) {
				continue
			}

			pubTS := now.Unix()
			if ms := parseEpochMillisStr(it.PTime); ms > 0 {
				pubTS = clampPublishedTS(ms/1000, now.Unix())
			}
			if now.Unix()-pubTS > 48*3600 {
				continue
			}

			tag := "官方公告"
			switch annType {
			case "announcements-new-listings":
				tag = "新币上线"
			case "announcements-delistings":
				tag = "下架通知"
			case "announcements-jumpstart":
				tag = "Jumpstart"
			case "announcements-trading-updates":
				tag = "交易规则"
			}

			out = append(out, model.RawItem{
				SourceName:       feedSourceName(feed),
				SourceType:       "okx_announcements",
				SourceTier:       "primary",
				ExternalID:       "okx:" + link,
				Title:            fmt.Sprintf("[OKX %s] %s", tag, title),
				Summary:          fmt.Sprintf("交易所: OKX 官方公告中心 (%s)\n公告标题: %s", tag, title),
				URL:              link,
				PublishedAt:      pubTS,
				CategoryHint:     cat,
				BypassRuleFilter: true,
			})
		}
	}
	return out, nil
}

func parseEpochMillisStr(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	var v int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0
		}
		v = v*10 + int64(c-'0')
	}
	return v
}

// =============================================================================
// Shared helpers
// =============================================================================

func buildUpperSet(list []string) map[string]bool {
	if len(list) == 0 {
		return nil
	}
	m := make(map[string]bool, len(list))
	for _, s := range list {
		if t := strings.ToUpper(strings.TrimSpace(s)); t != "" {
			m[t] = true
		}
	}
	return m
}

func defaultCategory(hint, fallback string) string {
	if c := strings.TrimSpace(hint); c != "" {
		return c
	}
	return fallback
}

func containsAny(text string, keywords []string) bool {
	for _, kw := range keywords {
		if kw != "" && strings.Contains(text, kw) {
			return true
		}
	}
	return false
}
