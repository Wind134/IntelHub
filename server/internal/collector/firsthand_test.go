package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"intel-hub/internal/config"
)

func TestParseNASDAQHaltsXML(t *testing.T) {
	// Include UTF-8 BOM + real NASDAQ namespace format, mixing T1/H10 with LUDP noise.
	raw := "\xef\xbb\xbf" + `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:ndaq="http://www.nasdaqtrader.com/">
  <channel>
    <item>
      <title>NVDA</title>
      <ndaq:HaltDate>12/14/2026</ndaq:HaltDate>
      <ndaq:HaltTime>09:35:00.000</ndaq:HaltTime>
      <ndaq:IssueSymbol>NVDA</ndaq:IssueSymbol>
      <ndaq:IssueName>NVIDIA Corporation</ndaq:IssueName>
      <ndaq:Market>NASDAQ</ndaq:Market>
      <ndaq:ReasonCode>T1</ndaq:ReasonCode>
    </item>
    <item>
      <title>PENNY</title>
      <ndaq:HaltDate>12/14/2026</ndaq:HaltDate>
      <ndaq:HaltTime>09:40:00.000</ndaq:HaltTime>
      <ndaq:IssueSymbol>PENNY</ndaq:IssueSymbol>
      <ndaq:IssueName>Penny Stock Inc</ndaq:IssueName>
      <ndaq:Market>NASDAQ</ndaq:Market>
      <ndaq:ReasonCode>LUDP</ndaq:ReasonCode>
    </item>
    <item>
      <title>FRAUD</title>
      <ndaq:HaltDate>12/14/2026</ndaq:HaltDate>
      <ndaq:HaltTime>10:00:00.000</ndaq:HaltTime>
      <ndaq:IssueSymbol>FRAUD</ndaq:IssueSymbol>
      <ndaq:IssueName>Fraud Corp</ndaq:IssueName>
      <ndaq:Market>NASDAQ</ndaq:Market>
      <ndaq:ReasonCode>H10</ndaq:ReasonCode>
    </item>
  </channel>
</rss>`
	feed := config.FeedConfig{Name: "nasdaq-halts", Label: "NASDAQ 停牌", Type: "nasdaq_halt", Tier: "primary", Category: "finance"}
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	items, err := parseNASDAQHaltsXML([]byte(raw), feed, now)
	if err != nil {
		t.Fatalf("parseNASDAQHaltsXML failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 major halts (T1 & H10), got %d", len(items))
	}
	if items[0].SourceName != "一手 · NASDAQ 停牌" || items[0].SourceTier != "primary" {
		t.Fatalf("unexpected source metadata: %q / %q", items[0].SourceName, items[0].SourceTier)
	}
	if !strings.Contains(items[0].Title, "NVDA") || !strings.Contains(items[0].Title, "T1") {
		t.Fatalf("unexpected title: %s", items[0].Title)
	}
	if items[0].URL == items[1].URL {
		t.Fatalf("expected distinct canonical URLs per halt to avoid L2 urlHash collision")
	}
}

func TestParseSECEFTS8KJSON(t *testing.T) {
	raw := `{
		"hits": {
			"hits": [
				{
					"_id": "0001045810-26-000012:nvda-20261214.htm",
					"_source": {
						"ciks": ["0001045810"],
						"display_names": ["NVIDIA CORP  (NVDA)  (CIK 0001045810)"],
						"form": "8-K",
						"adsh": "0001045810-26-000012",
						"file_date": "2026-12-14",
						"items": ["2.02", "9.01"]
					}
				},
				{
					"_id": "0001045810-26-000013:nvda-701.htm",
					"_source": {
						"ciks": ["0001045810"],
						"display_names": ["NVIDIA CORP  (NVDA)  (CIK 0001045810)"],
						"form": "8-K",
						"adsh": "0001045810-26-000013",
						"file_date": "2026-12-14",
						"items": ["7.01"]
					}
				},
				{
					"_id": "0009999999-26-000001:small.htm",
					"_source": {
						"ciks": ["0009999999"],
						"display_names": ["Tiny Microcap LLC  (TINY)  (CIK 0009999999)"],
						"form": "8-K",
						"adsh": "0009999999-26-000001",
						"file_date": "2026-12-14",
						"items": ["5.02"]
					}
				}
			]
		}
	}`
	feed := config.FeedConfig{Name: "sec-8k", Label: "SEC 8-K", Type: "sec_efts_8k", Tier: "primary", Category: "finance"}
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	items, err := parseSECEFTS8KJSON([]byte(raw), feed, now)
	if err != nil {
		t.Fatalf("parseSECEFTS8KJSON failed: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 high-signal watched filing, got %d", len(items))
	}
	if !strings.Contains(items[0].Title, "NVDA") || !strings.Contains(items[0].Title, "Item 2.02") {
		t.Fatalf("unexpected title: %s", items[0].Title)
	}
	if items[0].URL != "https://www.sec.gov/Archives/edgar/data/1045810/000104581026000012/nvda-20261214.htm" {
		t.Fatalf("unexpected filing URL: %s", items[0].URL)
	}
}

func TestParseHKEXFilingsJSON(t *testing.T) {
	raw := `{
		"newsInfoLst": [
			{
				"newsId": 1001,
				"lTxt": "公告及通告 - [盈利預喜 / 內幕消息]",
				"title": "正面盈利預告",
				"webPath": "/listedco/listconews/sehk/2026/1214/test1.pdf",
				"relTime": "14/12/2026 20:30",
				"stock": [{"sc": "00700", "sn": "騰訊控股"}]
			},
			{
				"newsId": 1002,
				"lTxt": "月報表",
				"title": "截至2026年11月30日止月份之股份發行人的證券變動月報表",
				"webPath": "/listedco/listconews/sehk/2026/1214/test2.pdf",
				"relTime": "14/12/2026 20:31",
				"stock": [{"sc": "00700", "sn": "騰訊控股"}]
			},
			{
				"newsId": 1003,
				"lTxt": "公告及通告 - [盈利警告]",
				"title": "盈利警告",
				"webPath": "/listedco/listconews/sehk/2026/1214/test3.pdf",
				"relTime": "14/12/2026 20:32",
				"stock": [{"sc": "09991", "sn": "非監控小盤股"}]
			}
		]
	}`
	feed := config.FeedConfig{Name: "hkex-filings", Label: "港交所披露易", Type: "hkex_filings", Tier: "primary", Category: "finance"}
	watch := map[string]bool{"00700": true}
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	items, err := parseHKEXFilingsJSON([]byte(raw), feed, watch, now)
	if err != nil {
		t.Fatalf("parseHKEXFilingsJSON failed: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 filtered HKEX filing, got %d", len(items))
	}
	if items[0].ExternalID != "hkex:1001" || !items[0].TraditionalZh {
		t.Fatalf("unexpected item: %+v", items[0])
	}
	if items[0].URL != "https://www1.hkexnews.hk/listedco/listconews/sehk/2026/1214/test1.pdf" {
		t.Fatalf("unexpected URL: %s", items[0].URL)
	}
}

func TestParseCNINFOJSON(t *testing.T) {
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	recentMS := now.Add(-2 * time.Hour).UnixMilli()
	raw := `{
		"announcements": [
			{
				"secCode": "002475",
				"secName": "立讯精密",
				"announcementId": "1225645371",
				"announcementTitle": "立讯精密工业股份有限公司2026年年度业绩预告",
				"announcementTime": ` + itoa64(recentMS) + `,
				"adjunctUrl": "finalpage/2026-12-14/1225645371.PDF",
				"pageColumn": "SZZB"
			},
			{
				"secCode": "300501",
				"secName": "海顺新材",
				"announcementId": "1225645372",
				"announcementTitle": "独立董事候选人声明与承诺",
				"announcementTime": ` + itoa64(recentMS) + `,
				"adjunctUrl": "finalpage/2026-12-14/1225645372.PDF",
				"pageColumn": "SZCY"
			},
			{
				"secCode": "688033",
				"secName": "*ST天宜",
				"announcementId": "1225645373",
				"announcementTitle": "2026年业绩预告",
				"announcementTime": ` + itoa64(recentMS) + `,
				"adjunctUrl": "finalpage/2026-12-14/1225645373.PDF",
				"pageColumn": "SHKCB"
			}
		]
	}`
	feed := config.FeedConfig{Name: "cninfo-filings", Label: "巨潮A股公告", Type: "cninfo_filings", Tier: "primary", Category: "finance"}
	items, err := parseCNINFOJSON([]byte(raw), feed, now)
	if err != nil {
		t.Fatalf("parseCNINFOJSON failed: %v", err)
	}
	if len(items) != 1 || items[0].ExternalID != "cninfo:1225645371" {
		t.Fatalf("expected only 002475 earnings forecast, got %+v", items)
	}
}

func TestPolymarketTrackerSlidingWindowAndCooldown(t *testing.T) {
	tr := newPolymarketTracker()
	feed := config.FeedConfig{
		Name:         "polymarket-radar",
		Label:        "Polymarket 赔率异动",
		Type:         "polymarket_mover",
		Tier:         "primary",
		Category:     "world",
		MinVolumeUSD: 250000,
		MinDeltaPct:  12,
		WindowMin:    15,
	}

	makePayload := func(fedProb, eplProb string) []byte {
		return []byte(`[
			{
				"id": "m_fed",
				"slug": "will-the-fed-cut-rates-in-january",
				"question": "Will the Fed cut rates in January?",
				"outcomes": "[\"Yes\", \"No\"]",
				"outcomePrices": "[\"` + fedProb + `\", \"0.5\"]",
				"volume24hr": 1200000,
				"events": [{"slug": "fed-january-rate", "title": "Fed January Rate Decision"}]
			},
			{
				"id": "m_epl",
				"slug": "will-arsenal-win-epl",
				"question": "Will Arsenal win the English Premier League?",
				"outcomes": "[\"Yes\", \"No\"]",
				"outcomePrices": "[\"` + eplProb + `\", \"0.5\"]",
				"volume24hr": 900000,
				"events": [{"slug": "epl-2027-champion", "title": "EPL: 2027 Champion"}]
			},
			{
				"id": "m_thin",
				"slug": "thin-market",
				"question": "Will thin market move?",
				"outcomes": "[\"Yes\", \"No\"]",
				"outcomePrices": "[\"` + fedProb + `\", \"0.5\"]",
				"volume24hr": 50000
			}
		]`)
	}

	t0 := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	// Poll 1: establish baseline (0 alerts)
	items, err := tr.evaluateJSON(makePayload("0.30", "0.20"), feed, t0)
	if err != nil || len(items) != 0 {
		t.Fatalf("expected 0 items on baseline poll, got %d (err=%v)", len(items), err)
	}
	// Poll 2 (+5m): small 5pp move -> 0 alerts; EPL huge jump filtered out as sports!
	items, err = tr.evaluateJSON(makePayload("0.35", "0.80"), feed, t0.Add(5*time.Minute))
	if err != nil || len(items) != 0 {
		t.Fatalf("expected 0 items on small move + sports exclusion, got %d (err=%v)", len(items), err)
	}
	// Poll 3 (+10m): Fed jumps to 48% (+18pp vs 30%) -> 1 alert!
	items, err = tr.evaluateJSON(makePayload("0.48", "0.95"), feed, t0.Add(10*time.Minute))
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 alert on +18pp jump, got %d (err=%v)", len(items), err)
	}
	if !strings.Contains(items[0].Title, "30.0%") || !strings.Contains(items[0].Title, "48.0%") {
		t.Fatalf("unexpected polymarket alert title: %s", items[0].Title)
	}
	// Poll 4 (+12m): continues jumping to 65%, must be suppressed by 60m cooldown
	items, err = tr.evaluateJSON(makePayload("0.65", "0.95"), feed, t0.Add(12*time.Minute))
	if err != nil || len(items) != 0 {
		t.Fatalf("expected cooldown suppression, got %d", len(items))
	}
	// Poll 5 (+75m & +80m): after cooldown expires, a fresh jump fires again
	_, _ = tr.evaluateJSON(makePayload("0.65", "0.95"), feed, t0.Add(75*time.Minute))
	items, err = tr.evaluateJSON(makePayload("0.45", "0.95"), feed, t0.Add(80*time.Minute))
	if err != nil || len(items) != 1 {
		t.Fatalf("expected alert after cooldown expiry, got %d (err=%v)", len(items), err)
	}
	if !strings.Contains(items[0].Title, "骤降") {
		t.Fatalf("expected downward move label, got: %s", items[0].Title)
	}
}

func TestParseHNVelocityAndHFModels(t *testing.T) {
	now := time.Date(2026, 12, 14, 13, 20, 0, 0, time.UTC)
	hnRaw := `{
		"hits": [
			{"objectID":"50889013","title":"DeepSeek-v4.1-Flash-1214","url":"https://api-docs.deepseek.com/updates/","author":"alice","points":187,"num_comments":65,"created_at_i":` + itoa64(now.Add(-25*time.Minute).Unix()) + `},
			{"objectID":"50889014","title":"Slow post","url":"https://example.com/slow","author":"bob","points":22,"num_comments":5,"created_at_i":` + itoa64(now.Add(-20*time.Minute).Unix()) + `}
		]
	}`
	hnFeed := config.FeedConfig{Name: "hn-velocity", Label: "HN 极速热榜", Type: "hn_velocity", Category: "ai"}
	hnItems, err := parseHNVelocityJSON([]byte(hnRaw), hnFeed, 40, 25, 45, now)
	if err != nil || len(hnItems) != 1 || hnItems[0].ExternalID != "hn:50889013" {
		t.Fatalf("unexpected hn items: %+v (err=%v)", hnItems, err)
	}

	hfRaw := `[
		{"id":"deepseek-ai/DeepSeek-V4.1-Flash-1214","pipeline_tag":"image-text-to-text","library_name":"transformers","likes":660,"createdAt":"2026-12-14T11:00:00.000Z"},
		{"id":"deepseek-ai/DeepSeek-V4.1-GGUF","pipeline_tag":"text-generation","library_name":"gguf","likes":10,"createdAt":"2026-12-14T11:05:00.000Z"},
		{"id":"deepseek-ai/Old-Model-2025","pipeline_tag":"text-generation","library_name":"transformers","likes":999,"createdAt":"2025-10-01T00:00:00.000Z"}
	]`
	hfFeed := config.FeedConfig{Name: "hf-frontier", Label: "HuggingFace 前沿模型", Type: "hf_models", Tier: "primary", Category: "ai"}
	hfItems, err := parseHFModelsJSON([]byte(hfRaw), hfFeed, "deepseek-ai", now)
	if err != nil || len(hfItems) != 1 || hfItems[0].ExternalID != "hf:deepseek-ai/DeepSeek-V4.1-Flash-1214" {
		t.Fatalf("unexpected hf items: %+v (err=%v)", hfItems, err)
	}
}

func TestFetchSECEFTS8KOverMockHTTP(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hits":{"hits":[{"_id":"0000320193-26-000010:aapl-8k.htm","_source":{"ciks":["0000320193"],"display_names":["Apple Inc. (AAPL) (CIK 0000320193)"],"form":"8-K","adsh":"0000320193-26-000010","file_date":"2026-12-14","items":["5.02"]}}]}}`))
	}))
	defer srv.Close()

	poller := &FeedPoller{
		httpClient:   srv.Client(),
		secUserAgent: "TestAgent/1.0 (test@example.com)",
		polymarket:   newPolymarketTracker(),
	}
	feed := config.FeedConfig{Name: "sec-8k", Label: "SEC 8-K", Type: "sec_efts_8k", Tier: "primary", URL: srv.URL}
	items, err := poller.fetchSECEFTS8K(context.Background(), feed)
	if err != nil {
		t.Fatalf("fetchSECEFTS8K failed: %v", err)
	}
	if gotUA != "TestAgent/1.0 (test@example.com)" {
		t.Fatalf("expected custom SEC User-Agent, got %q", gotUA)
	}
	if len(items) != 1 || !strings.Contains(items[0].Title, "AAPL") {
		t.Fatalf("unexpected items: %+v", items)
	}
}

func itoa64(v int64) string {
	return time.Unix(0, 0).Add(0).Format("") + formatInt64(v)
}

func formatInt64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func TestParseOKXAnnouncementsJSON(t *testing.T) {
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	recentMS := formatInt64(now.Add(-30 * time.Minute).UnixMilli())
	oldMS := formatInt64(now.Add(-72 * time.Hour).UnixMilli())

	raw := `{
		"code": "0",
		"data": [{
			"details": [
				{
					"annType": "announcements-new-listings",
					"title": "OKX to list BTCXYZ perpetual futures",
					"url": "https://www.okx.com/help/okx-to-list-btcxyz",
					"pTime": "` + recentMS + `"
				},
				{
					"annType": "announcements-activity",
					"title": "Weekend trading carnival bonus",
					"url": "https://www.okx.com/help/weekend-promo",
					"pTime": "` + recentMS + `"
				},
				{
					"annType": "announcements-delistings",
					"title": "Delisting of OLDUSDT spot pair",
					"url": "https://www.okx.com/help/delisting-oldusdt",
					"pTime": "` + oldMS + `"
				}
			]
		}]
	}`

	feed := config.FeedConfig{Name: "okx-announcements", Label: "OKX 公告", Type: "okx_announcements", Tier: "primary", Category: "finance"}
	items, err := parseOKXAnnouncementsJSON([]byte(raw), feed, now)
	if err != nil {
		t.Fatalf("parseOKXAnnouncementsJSON failed: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 recent high-signal OKX item (promo + stale dropped), got %d: %+v", len(items), items)
	}
	if !strings.Contains(items[0].Title, "新币上线") || items[0].SourceType != "okx_announcements" {
		t.Fatalf("unexpected OKX item: %+v", items[0])
	}
}

func TestParseSECForm4JSONWithWatch(t *testing.T) {
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
	raw := `{
		"hits": {
			"hits": [
				{
					"_id": "0001045810-26-000101:form4.xml",
					"_source": {
						"ciks": ["0001045810"],
						"display_names": ["Jensen Huang (CIK 0001197649)", "NVIDIA CORP  (NVDA)  (CIK 0001045810)"],
						"form": "4",
						"adsh": "0001045810-26-000101",
						"file_date": "2026-12-17"
					}
				},
				{
					"_id": "0000320193-26-000202:form4.xml",
					"_source": {
						"ciks": ["0000320193"],
						"display_names": ["Tim Cook (CIK 0001214156)", "Apple Inc.  (AAPL)  (CIK 0000320193)"],
						"form": "4",
						"adsh": "0000320193-26-000202",
						"file_date": "2026-12-17"
					}
				}
			]
		}
	}`
	feed := config.FeedConfig{Name: "sec-form4", Label: "SEC Form 4", Type: "sec_form4", Tier: "primary", Category: "finance"}
	items, err := parseSECForm4JSONWithWatch([]byte(raw), feed, map[string]bool{"NVDA": true}, now)
	if err != nil {
		t.Fatalf("parseSECForm4JSONWithWatch failed: %v", err)
	}
	if len(items) != 1 || items[0].ExternalID != "secf4:0001045810-26-000101" {
		t.Fatalf("expected only custom-watched NVDA Form 4, got %+v", items)
	}
	if !strings.Contains(items[0].Title, "Jensen Huang") {
		t.Fatalf("expected reporter name in Form 4 title, got %s", items[0].Title)
	}
}

func TestCustomStockWatchFiltering(t *testing.T) {
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)

	// 1. SEC 8-K strictly respects non-empty custom watch set (even if another major ticker has high-signal Item)
	raw8k := `{
		"hits": {
			"hits": [
				{
					"_id": "0000320193-26-000012:aapl.htm",
					"_source": {
						"ciks": ["0000320193"],
						"display_names": ["Apple Inc. (AAPL) (CIK 0000320193)"],
						"form": "8-K",
						"adsh": "0000320193-26-000012",
						"file_date": "2026-12-17",
						"items": ["2.02"]
					}
				},
				{
					"_id": "0001045810-26-000012:nvda.htm",
					"_source": {
						"ciks": ["0001045810"],
						"display_names": ["NVIDIA CORP (NVDA) (CIK 0001045810)"],
						"form": "8-K",
						"adsh": "0001045810-26-000012",
						"file_date": "2026-12-17",
						"items": ["2.02"]
					}
				}
			]
		}
	}`
	feed8k := config.FeedConfig{Name: "sec-8k", Label: "SEC 8-K", Type: "sec_efts_8k", Tier: "primary", Category: "finance"}
	got8k, err := parseSECEFTS8KJSONWithWatch([]byte(raw8k), feed8k, map[string]bool{"NVDA": true}, now)
	if err != nil || len(got8k) != 1 || !strings.Contains(got8k[0].Title, "NVDA") {
		t.Fatalf("expected strict custom watch filtering to NVDA on SEC 8-K, got %+v (err=%v)", got8k, err)
	}

	// 2. NASDAQ Halts strictly filters to custom watch when non-empty
	rawHalt := `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:ndaq="http://www.nasdaqtrader.com/">
  <channel>
    <item>
      <title>NVDA</title>
      <ndaq:HaltDate>12/17/2026</ndaq:HaltDate>
      <ndaq:HaltTime>09:35:00.000</ndaq:HaltTime>
      <ndaq:IssueSymbol>NVDA</ndaq:IssueSymbol>
      <ndaq:IssueName>NVIDIA Corporation</ndaq:IssueName>
      <ndaq:Market>NASDAQ</ndaq:Market>
      <ndaq:ReasonCode>T1</ndaq:ReasonCode>
    </item>
    <item>
      <title>TSLA</title>
      <ndaq:HaltDate>12/17/2026</ndaq:HaltDate>
      <ndaq:HaltTime>09:40:00.000</ndaq:HaltTime>
      <ndaq:IssueSymbol>TSLA</ndaq:IssueSymbol>
      <ndaq:IssueName>Tesla Inc</ndaq:IssueName>
      <ndaq:Market>NASDAQ</ndaq:Market>
      <ndaq:ReasonCode>T1</ndaq:ReasonCode>
    </item>
  </channel>
</rss>`
	feedHalt := config.FeedConfig{Name: "nasdaq-halts", Label: "NASDAQ 停牌", Type: "nasdaq_halt", Tier: "primary", Category: "finance"}
	gotHalt, err := parseNASDAQHaltsXMLWithWatch([]byte(rawHalt), feedHalt, map[string]bool{"TSLA": true}, now)
	if err != nil || len(gotHalt) != 1 || !strings.Contains(gotHalt[0].Title, "TSLA") {
		t.Fatalf("expected strict custom watch filtering to TSLA on NASDAQ halts, got %+v (err=%v)", gotHalt, err)
	}

	// 3. CNINFO strictly filters to custom A-share watch when non-empty
	recentMS := formatInt64(now.Add(-1 * time.Hour).UnixMilli())
	rawCN := `{
		"announcements": [
			{
				"secCode": "002475",
				"secName": "立讯精密",
				"announcementId": "1225645381",
				"announcementTitle": "2026年年度业绩预告",
				"announcementTime": ` + recentMS + `,
				"adjunctUrl": "finalpage/2026-12-17/1225645381.PDF",
				"pageColumn": "SZZB"
			},
			{
				"secCode": "600519",
				"secName": "贵州茅台",
				"announcementId": "1225645382",
				"announcementTitle": "2026年年度业绩预告",
				"announcementTime": ` + recentMS + `,
				"adjunctUrl": "finalpage/2026-12-17/1225645382.PDF",
				"pageColumn": "SHZB"
			}
		]
	}`
	feedCN := config.FeedConfig{Name: "cninfo-filings", Label: "巨潮A股公告", Type: "cninfo_filings", Tier: "primary", Category: "finance"}
	gotCN, err := parseCNINFOJSONWithWatch([]byte(rawCN), feedCN, map[string]bool{"600519": true}, now)
	if err != nil || len(gotCN) != 1 || gotCN[0].ExternalID != "cninfo:1225645382" {
		t.Fatalf("expected strict custom watch filtering to 600519 on CNINFO, got %+v (err=%v)", gotCN, err)
	}
}
