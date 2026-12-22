package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"intel-hub/internal/capital"
	"intel-hub/internal/collector"
	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

const (
	edgeRawEventBatchSize      = 100
	edgeRawEventMaxBytes       = 512 * 1024
	edgeRawItemMaxSummaryBytes = 32 * 1024
	edgeCNBatchSize            = 200
)

var edgeShanghaiTZ = time.FixedZone("Asia/Shanghai", 8*3600)

type edgeClient struct {
	hubURL string
	token  string
	region string
	http   *http.Client
}

func newEdgeClient(hubURL, token, region string) *edgeClient {
	return &edgeClient{
		hubURL: strings.TrimRight(strings.TrimSpace(hubURL), "/"),
		token:  strings.TrimSpace(token),
		region: strings.ToLower(strings.TrimSpace(region)),
		http:   &http.Client{Timeout: 25 * time.Second},
	}
}

func (c *edgeClient) newReq(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.hubURL+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "IntelHub-EdgeWorker/"+c.region)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

func (c *edgeClient) postJSON(ctx context.Context, path string, body any) error {
	req, err := c.newReq(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("POST %s returned http %d: %s", path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (c *edgeClient) getJSON(ctx context.Context, path string, out any) error {
	req, err := c.newReq(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET %s returned http %d: %s", path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func splitRawEventBatches(items []model.RawItem, maxItems, maxBytes int) [][]model.RawItem {
	if len(items) == 0 {
		return nil
	}
	if maxItems <= 0 {
		maxItems = edgeRawEventBatchSize
	}
	if maxBytes <= 0 {
		maxBytes = edgeRawEventMaxBytes
	}
	var batches [][]model.RawItem
	var cur []model.RawItem
	curBytes := 64 // JSON envelope overhead
	for _, it := range items {
		if len(it.Summary) > edgeRawItemMaxSummaryBytes {
			it.Summary = truncateUTF8(it.Summary, edgeRawItemMaxSummaryBytes)
		}
		raw, err := json.Marshal(it)
		itemSize := len(raw) + 2
		if err != nil {
			itemSize = len(it.Title) + len(it.Summary) + 256
		}
		if len(cur) > 0 && (len(cur) >= maxItems || curBytes+itemSize > maxBytes) {
			batches = append(batches, cur)
			cur = nil
			curBytes = 64
		}
		cur = append(cur, it)
		curBytes += itemSize
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	return batches
}

func (c *edgeClient) pushRawEvents(ctx context.Context, items []model.RawItem) error {
	if len(items) == 0 {
		return c.postJSON(ctx, "/api/v1/ingest/raw-events", map[string]any{
			"source_region": c.region,
			"items":         []model.RawItem{},
		})
	}
	for _, batch := range splitRawEventBatches(items, edgeRawEventBatchSize, edgeRawEventMaxBytes) {
		err := c.postJSON(ctx, "/api/v1/ingest/raw-events", map[string]any{
			"source_region": c.region,
			"items":         batch,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *edgeClient) pushCNETFData(
	ctx context.Context,
	mode, dataAsOf, sourceLabel string,
	itemCount int,
	daily []capital.CNETFDaily,
	buckets []capital.CNIntradayBucket,
	holders []capital.CNETFHolder,
) (int, error) {
	var chunks []capital.CNIngestPayload
	for start := 0; start < len(buckets); start += edgeCNBatchSize {
		end := start + edgeCNBatchSize
		if end > len(buckets) {
			end = len(buckets)
		}
		chunks = append(chunks, capital.CNIngestPayload{
			SourceRegion: c.region,
			Mode:         mode,
			Buckets:      buckets[start:end],
		})
	}
	for start := 0; start < len(daily); start += edgeCNBatchSize {
		end := start + edgeCNBatchSize
		if end > len(daily) {
			end = len(daily)
		}
		chunks = append(chunks, capital.CNIngestPayload{
			SourceRegion: c.region,
			Mode:         mode,
			DailyRows:    daily[start:end],
		})
	}
	if mode == "eod" {
		for start := 0; start < len(holders); start += edgeCNBatchSize {
			end := start + edgeCNBatchSize
			if end > len(holders) {
				end = len(holders)
			}
			chunks = append(chunks, capital.CNIngestPayload{
				SourceRegion: c.region,
				Mode:         mode,
				Holders:      holders[start:end],
			})
		}
	}
	if len(chunks) == 0 {
		if mode != "eod" {
			return 0, nil
		}
		chunks = append(chunks, capital.CNIngestPayload{
			SourceRegion: c.region,
			Mode:         mode,
		})
	}
	last := len(chunks) - 1
	chunks[last].DataAsOf = dataAsOf
	chunks[last].SourceLabel = sourceLabel
	chunks[last].ItemCount = itemCount
	chunks[last].FinalBatch = true

	for _, ch := range chunks {
		if err := c.postJSON(ctx, "/api/v1/capital/cn/ingest", ch); err != nil {
			return len(chunks), err
		}
	}
	return len(chunks), nil
}

func runEdgeWorker(args []string) {
	fs := flag.NewFlagSet("edge-worker", flag.ExitOnError)
	cfgPath := fs.String("config", "", "path to config.yaml")
	hubURLFlag := fs.String("hub-url", "", "override primary hub URL")
	regionFlag := fs.String("region", "", "override region code (e.g. cn)")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath, "~/.hermes/.env", "~/.hermes/intel/.env", "~/.hermes/intel/edge-collector.env")
	if err != nil {
		log.Fatalf("[edge-worker] load config failed: %v", err)
	}
	localRegion := strings.ToLower(strings.TrimSpace(*regionFlag))
	if localRegion == "" {
		localRegion = cfg.NormalizedRegion()
	}
	if localRegion == "" || localRegion == "auto" {
		log.Fatalf("[edge-worker] explicit region is required (e.g. server.region: cn or --region cn)")
	}
	hubURL := strings.TrimRight(strings.TrimSpace(*hubURLFlag), "/")
	if hubURL == "" {
		hubURL = strings.TrimRight(strings.TrimSpace(cfg.Edge.HubURL), "/")
	}
	if hubURL == "" {
		log.Fatalf("[edge-worker] hub_url is required (edge.hub_url or INTEL_HUB_URL)")
	}
	stateDB := config.ExpandPath(cfg.Edge.StateDBPath)
	if stateDB == "" {
		log.Fatalf("[edge-worker] edge state_db_path is empty")
	}
	if cfg.Server.DBPath != "" && filepath.Clean(stateDB) == filepath.Clean(config.ExpandPath(cfg.Server.DBPath)) {
		log.Fatalf("[edge-worker] refusing to use primary db_path (%s) as edge state db", stateDB)
	}

	st, err := store.Open(stateDB)
	if err != nil {
		log.Fatalf("[edge-worker] open state db (%s) failed: %v", stateDB, err)
	}
	defer st.Close()

	client := newEdgeClient(hubURL, cfg.Edge.APIToken, localRegion)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	enableFeeds := cfg.Edge.IsFeedsEnabled()
	enableCNETF := localRegion == "cn" && cfg.Edge.IsCNETFEnabled()
	log.Printf("[edge-worker] starting (region=%s, hub=%s, state_db=%s, feeds=%v, cn_etf=%v, tushare=%v)",
		localRegion, hubURL, stateDB, enableFeeds, enableCNETF, strings.TrimSpace(cfg.Server.TushareToken) != "")

	var wg sync.WaitGroup

	// Immediate + periodic heartbeat so primary skips duplicate local fetches right away.
	sendHeartbeat := func() {
		hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := client.pushRawEvents(hctx, nil); err != nil {
			log.Printf("[edge-worker:heartbeat] failed: %v", err)
		}
	}
	sendHeartbeat()

	wg.Add(1)
	go func() {
		defer wg.Done()
		interval := time.Duration(cfg.Edge.HeartbeatSec) * time.Second
		if interval < 30*time.Second {
			interval = 120 * time.Second
		}
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				sendHeartbeat()
			}
		}
	}()

	var feedPoller *collector.FeedPoller
	if enableFeeds {
		localCount := 0
		for _, f := range cfg.Feeds {
			if f.Enabled && f.EffectiveRegion() == localRegion {
				localCount++
			}
		}
		log.Printf("[edge-worker:feeds] matched %d enabled feeds for region=%s", localCount, localRegion)

		feedPoller = collector.NewFeedPoller(cfg.Feeds, st, func(pctx context.Context, items []model.RawItem) {
			if len(items) == 0 {
				return
			}
			pushCtx, cancel := context.WithTimeout(pctx, 30*time.Second)
			defer cancel()
			if err := client.pushRawEvents(pushCtx, items); err != nil {
				log.Printf("[edge-worker:feeds] push %d items from %s failed: %v", len(items), items[0].SourceName, err)
				return
			}
			log.Printf("[edge-worker:feeds] pushed %d items from %s", len(items), items[0].SourceName)
		})
		feedPoller.SetSECUserAgent(cfg.Server.SECUserAgent)
		feedPoller.SetRegionMode(localRegion, true, nil)

		syncStockWatchlistFromHub(ctx, client, st, feedPoller)
		feedPoller.Start(ctx)

		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(15 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					syncStockWatchlistFromHub(ctx, client, st, feedPoller)
				}
			}
		}()
	}

	if enableCNETF {
		capRepo := capital.NewRepo(st)
		if err := capRepo.Migrate(); err != nil {
			log.Fatalf("[edge-worker:cn_etf] capital migrate failed: %v", err)
		}
		cnCol := capital.NewCNCollector(capRepo, cfg.Server.TushareToken)
		var cnMu sync.Mutex

		runEOD := func(dailyDays, bucketDays int, label string) {
			if !cnMu.TryLock() {
				log.Printf("[edge-worker:cn_etf] skipping %s: previous sync still running", label)
				return
			}
			defer cnMu.Unlock()
			sctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()

			syncCNWatchlistFromHub(sctx, client, capRepo)
			start := time.Now()
			if err := cnCol.SyncAll(sctx, false); err != nil {
				log.Printf("[edge-worker:cn_etf] %s sync failed: %v", label, err)
				return
			}
			daily, buckets, holders, err := capRepo.ExportRecentCNETFData(sctx, dailyDays, bucketDays)
			if err != nil {
				log.Printf("[edge-worker:cn_etf] %s export failed: %v", label, err)
				return
			}
			dataAsOf := ""
			itemCount := 0
			srcLabel := "CN Edge · 上交所/东财/腾讯 + Tushare Pro fund_share"
			if statuses, serr := capRepo.ListSyncStatuses(sctx); serr == nil {
				for _, s := range statuses {
					if s.Market == "cn_etf" {
						dataAsOf = s.DataAsOf
						itemCount = s.ItemCount
						if s.SourceLabel != "" {
							srcLabel = "CN Edge · " + s.SourceLabel
						}
						break
					}
				}
			}
			chunks, err := client.pushCNETFData(sctx, "eod", dataAsOf, srcLabel, itemCount, daily, buckets, holders)
			if err != nil {
				log.Printf("[edge-worker:cn_etf] %s push failed: %v", label, err)
				return
			}
			log.Printf("[edge-worker:cn_etf] %s completed in %s (as_of=%s, daily=%d, buckets=%d, holders=%d, chunks=%d)",
				label, time.Since(start).Round(time.Millisecond), dataAsOf, len(daily), len(buckets), len(holders), chunks)
		}

		runIntraday := func() error {
			if !cnMu.TryLock() {
				return nil
			}
			defer cnMu.Unlock()
			sctx, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()

			if err := cnCol.SyncAll(sctx, true); err != nil {
				return err
			}
			todayBJ := time.Now().In(edgeShanghaiTZ).Format("2006-01-02")
			dailyAll, bucketsAll, _, err := capRepo.ExportRecentCNETFData(sctx, 2, 2)
			if err != nil {
				return err
			}
			var dailyToday []capital.CNETFDaily
			for _, d := range dailyAll {
				if d.TradeDate == todayBJ {
					dailyToday = append(dailyToday, d)
				}
			}
			var bucketsToday []capital.CNIntradayBucket
			for _, b := range bucketsAll {
				if b.TradeDate == todayBJ {
					bucketsToday = append(bucketsToday, b)
				}
			}
			if len(dailyToday) == 0 && len(bucketsToday) == 0 {
				return nil
			}
			_, err = client.pushCNETFData(sctx, "intraday", todayBJ, "CN Edge · 盘中实时分桶观测", len(dailyToday), dailyToday, bucketsToday, nil)
			return err
		}

		// Initial EOD sync + backfill push on boot.
		wg.Add(1)
		go func() {
			defer wg.Done()
			runEOD(30, 15, "boot-eod")
		}()

		// 1-minute scheduler for CN trading sessions and official EOD windows.
		wg.Add(1)
		go func() {
			defer wg.Done()
			t := time.NewTicker(1 * time.Minute)
			defer t.Stop()
			lastSlot := ""
			intradayFails := 0
			var cooldownUntil time.Time
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					now := time.Now()
					nowBJ := now.In(edgeShanghaiTZ)
					todayBJ := nowBJ.Format("2006-01-02")
					wd := nowBJ.Weekday()
					isWeekday := wd != time.Saturday && wd != time.Sunday

					if _, intraday := capital.ElapsedCNTradingMinutes(now); intraday {
						if now.After(cooldownUntil) {
							if err := runIntraday(); err != nil {
								intradayFails++
								log.Printf("[edge-worker:cn_etf] intraday error (%d): %v", intradayFails, err)
								if intradayFails >= 2 {
									cooldownUntil = now.Add(5 * time.Minute)
								}
							} else {
								intradayFails = 0
							}
						}
					}

					isMorning := (isWeekday || wd == time.Saturday) && nowBJ.Hour() == 8 && nowBJ.Minute() >= 45
					isEvening := isWeekday && (
						(nowBJ.Hour() == 19 && nowBJ.Minute() >= 30) ||
						(nowBJ.Hour() == 21 && nowBJ.Minute() >= 30) ||
						(nowBJ.Hour() == 22 && nowBJ.Minute() >= 30))
					slot := fmt.Sprintf("%s-%02d", todayBJ, nowBJ.Hour())
					if (isMorning || isEvening) && lastSlot != slot {
						lastSlot = slot
						wg.Add(1)
						go func(lbl string) {
							defer wg.Done()
							runEOD(10, 3, lbl)
						}("sched-eod-" + slot)
					}
				}
			}
		}()
	}

	<-ctx.Done()
	log.Println("[edge-worker] shutting down gracefully...")
	done := make(chan struct{})
	go func() {
		if feedPoller != nil {
			feedPoller.Wait()
		}
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		log.Println("[edge-worker] shutdown timeout exceeded")
	}
}

func syncStockWatchlistFromHub(ctx context.Context, client *edgeClient, st *store.Store, poller *collector.FeedPoller) {
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var resp struct {
		Items []model.StockWatchItem `json:"items"`
	}
	if err := client.getJSON(sctx, "/api/v1/watchlist/stocks", &resp); err != nil {
		log.Printf("[edge-worker:watchlist] stock sync warn: %v", err)
		return
	}
	existing, _ := st.ListStockWatchlist(sctx)
	keep := make(map[string]bool, len(resp.Items))
	for _, it := range resp.Items {
		m, sym := model.NormalizeStockSymbol(it.Market, it.Symbol)
		if sym == "" {
			continue
		}
		keep[m+"|"+sym] = true
		_, _ = st.UpsertStockWatchItem(sctx, model.StockWatchItem{Market: m, Symbol: sym, Name: it.Name})
	}
	for _, ex := range existing {
		m, sym := model.NormalizeStockSymbol(ex.Market, ex.Symbol)
		if !keep[m+"|"+sym] {
			_ = st.DeleteStockWatchItem(sctx, m, sym)
		}
	}
	if poller != nil {
		poller.InvalidateStockWatchCache()
	}
}

func syncCNWatchlistFromHub(ctx context.Context, client *edgeClient, repo *capital.Repo) {
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var resp struct {
		Items []capital.WatchItem `json:"items"`
	}
	if err := client.getJSON(sctx, "/api/v1/capital/watchlist?market=cn_etf", &resp); err != nil {
		log.Printf("[edge-worker:watchlist] cn_etf sync warn: %v", err)
		return
	}
	if len(resp.Items) == 0 {
		return
	}
	existing, _ := repo.ListWatchlist(sctx, "cn_etf")
	keep := make(map[string]bool, len(resp.Items))
	for _, it := range resp.Items {
		it.Market = "cn_etf"
		keep[it.Code] = true
		_ = repo.UpsertWatchItem(sctx, it)
	}
	for _, ex := range existing {
		if !keep[ex.Code] {
			_ = repo.DeleteWatchItem(sctx, "cn_etf", ex.Code)
		}
	}
}
