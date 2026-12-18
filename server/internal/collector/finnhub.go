package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

type pricePoint struct {
	Price float64
	TS    int64
}

// FinnhubCollector streams real-time US equity quotes over free WebSocket (up to 50 symbols)
// to detect sudden 5m/15m anomalies, and polls Finnhub free REST market news.
type FinnhubCollector struct {
	cfg        config.FinnhubConfig
	store      *store.Store
	handler    Handler
	httpClient *http.Client

	mu            sync.Mutex
	history       map[string][]pricePoint
	lastAlertTS   map[string]int64
	etfSet        map[string]bool
	customSymbols []string
	activeCancel  context.CancelFunc
	wg            sync.WaitGroup
}

// Wait blocks until Finnhub WS and news goroutines exit.
func (f *FinnhubCollector) Wait() {
	f.wg.Wait()
}

// SetCustomSymbols overrides the subscribed US ticker list and triggers an immediate WS reconnect.
func (f *FinnhubCollector) SetCustomSymbols(symbols []string) {
	seen := make(map[string]bool, len(symbols))
	norm := make([]string, 0, len(symbols))
	for _, s := range symbols {
		u := strings.ToUpper(strings.TrimSpace(s))
		if u != "" && !seen[u] {
			seen[u] = true
			norm = append(norm, u)
		}
	}
	f.mu.Lock()
	changed := len(norm) != len(f.customSymbols)
	if !changed {
		for i := range norm {
			if norm[i] != f.customSymbols[i] {
				changed = true
				break
			}
		}
	}
	f.customSymbols = norm
	cancel := f.activeCancel
	f.mu.Unlock()
	if changed && cancel != nil {
		cancel()
	}
}

func (f *FinnhubCollector) activeSymbols() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.customSymbols) > 0 {
		out := make([]string, len(f.customSymbols))
		copy(out, f.customSymbols)
		return out
	}
	out := make([]string, 0, len(f.cfg.Symbols))
	for _, s := range f.cfg.Symbols {
		if u := strings.ToUpper(strings.TrimSpace(s)); u != "" {
			out = append(out, u)
		}
	}
	return out
}

func (f *FinnhubCollector) customSymbolSet() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.customSymbols) == 0 {
		return nil
	}
	m := make(map[string]bool, len(f.customSymbols))
	for _, s := range f.customSymbols {
		m[s] = true
	}
	return m
}

func NewFinnhubCollector(cfg config.FinnhubConfig, st *store.Store, handler Handler) *FinnhubCollector {
	etfs := make(map[string]bool, len(cfg.ETFSymbols))
	for _, s := range cfg.ETFSymbols {
		etfs[strings.ToUpper(strings.TrimSpace(s))] = true
	}
	return &FinnhubCollector{
		cfg:         cfg,
		store:       st,
		handler:     handler,
		httpClient:  &http.Client{Timeout: 15 * time.Second},
		history:     make(map[string][]pricePoint),
		lastAlertTS: make(map[string]int64),
		etfSet:      etfs,
	}
}

func (f *FinnhubCollector) Start(ctx context.Context) {
	if !f.cfg.Enabled || strings.TrimSpace(f.cfg.APIKey) == "" {
		return
	}
	if len(f.activeSymbols()) > 0 {
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			f.runWebSocketLoop(ctx)
		}()
	}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		f.runNewsLoop(ctx)
	}()
}

func (f *FinnhubCollector) runWebSocketLoop(ctx context.Context) {
	backoff := 3 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		wsCtx, wsCancel := context.WithCancel(ctx)
		f.mu.Lock()
		f.activeCancel = wsCancel
		f.mu.Unlock()

		connStart := time.Now()
		connected, err := f.connectAndStream(wsCtx)

		f.mu.Lock()
		f.activeCancel = nil
		f.mu.Unlock()
		wsCancel()

		if ctx.Err() != nil {
			return
		}
		// Custom watchlist reload intentionally canceled wsCtx; reconnect immediately.
		if wsCtx.Err() != nil {
			backoff = 3 * time.Second
			continue
		}
		if connected && time.Since(connStart) >= 30*time.Second {
			backoff = 3 * time.Second
		}
		msg := redactSecret(fmt.Sprintf("%v", err), f.cfg.APIKey)
		log.Printf("[collector:finnhub_ws] disconnected: %s (reconnecting in %v)", msg, backoff)
		_, _ = f.store.UpsertSourceError(ctx, "finnhub_ws", "finnhub_ws", msg)

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 60*time.Second {
			backoff *= 2
		}
	}
}

func redactSecret(msg, secret string) string {
	if msg == "" || strings.TrimSpace(secret) == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "***")
}

func (f *FinnhubCollector) connectAndStream(ctx context.Context) (bool, error) {
	wsURL := "wss://ws.finnhub.io?token=" + f.cfg.APIKey
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return false, err
	}
	defer conn.Close(websocket.StatusNormalClosure, "shutdown")
	conn.SetReadLimit(1 << 20)

	pingCtx, pingCancel := context.WithCancel(ctx)
	defer pingCancel()
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-ticker.C:
				pctx, cancel := context.WithTimeout(pingCtx, 5*time.Second)
				err := conn.Ping(pctx)
				cancel()
				if err != nil {
					_ = conn.CloseNow()
					return
				}
			}
		}
	}()

	symbols := f.activeSymbols()
	for _, sym := range symbols {
		sub, _ := json.Marshal(map[string]string{"type": "subscribe", "symbol": sym})
		if err := conn.Write(ctx, websocket.MessageText, sub); err != nil {
			return false, err
		}
	}
	_ = f.store.UpsertSourceSuccess(ctx, "finnhub_ws", "finnhub_ws", "", "", "")
	log.Printf("[collector:finnhub_ws] connected and subscribed to %d symbols", len(symbols))

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return true, err
		}
		var msg struct {
			Type string `json:"type"`
			Data []struct {
				Symbol string  `json:"s"`
				Price  float64 `json:"p"`
				TimeMS int64   `json:"t"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &msg); err != nil || msg.Type != "trade" {
			continue
		}
		for _, tr := range msg.Data {
			f.observeTrade(ctx, tr.Symbol, tr.Price, tr.TimeMS/1000)
		}
	}
}

func (f *FinnhubCollector) observeTrade(ctx context.Context, symbol string, price float64, ts int64) {
	if price <= 0 {
		return
	}
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	windowSec := int64(f.cfg.WindowMinutes) * 60
	if windowSec <= 0 {
		windowSec = 300
	}

	f.mu.Lock()
	pts := append(f.history[symbol], pricePoint{Price: price, TS: ts})
	// Trim points older than windowSec
	cutoff := ts - windowSec
	idx := 0
	for idx < len(pts) && pts[idx].TS < cutoff {
		idx++
	}
	if idx > 0 {
		pts = append([]pricePoint(nil), pts[idx:]...)
	}
	if len(pts) > 120 {
		pts = pts[len(pts)-120:]
	}
	f.history[symbol] = pts

	if len(pts) < 3 {
		f.mu.Unlock()
		return
	}
	base := pts[0].Price
	pct := (price - base) / base * 100.0
	threshold := f.cfg.StockThresholdPct
	if f.etfSet[symbol] {
		threshold = f.cfg.ETFThresholdPct
	}
	if threshold <= 0 {
		threshold = 3.5
	}

	if math.Abs(pct) < threshold {
		f.mu.Unlock()
		return
	}
	// Avoid firing twice for the same symbol within 15 minutes
	if ts-f.lastAlertTS[symbol] < 900 {
		f.mu.Unlock()
		return
	}
	f.lastAlertTS[symbol] = ts
	sparkline := make([]float64, 0, 12)
	step := len(pts) / 12
	if step < 1 {
		step = 1
	}
	for i := 0; i < len(pts); i += step {
		sparkline = append(sparkline, pts[i].Price)
	}
	f.mu.Unlock()

	dir := "急涨"
	if pct < 0 {
		dir = "急跌"
	}
	snapJSON, _ := json.Marshal(map[string]any{
		"symbol":     symbol,
		"price":      price,
		"base_price": base,
		"pct_change": math.Round(pct*100) / 100,
		"window_min": windowSec / 60,
		"sparkline":  sparkline,
	})

	item := model.RawItem{
		SourceName:       "finnhub:ws",
		SourceType:       "finnhub_ws",
		ExternalID:       fmt.Sprintf("fhws:%s:%d", symbol, ts/300),
		Title:            fmt.Sprintf("%s %d分钟%s %.2f%% (现价 $%.2f)", symbol, windowSec/60, dir, math.Abs(pct), price),
		Summary:          fmt.Sprintf("实时行情监控捕获 %s 在最近 %d 分钟内从 $%.2f 变动至 $%.2f (%.2f%%)。", symbol, windowSec/60, base, price, pct),
		URL:              fmt.Sprintf("https://finance.yahoo.com/quote/%s", symbol),
		PublishedAt:      ts,
		CategoryHint:     "finance",
		BypassRuleFilter: true,
		QuoteSnapshot:    string(snapJSON),
	}
	go f.handler(ctx, []model.RawItem{item})
}

func (f *FinnhubCollector) runNewsLoop(ctx context.Context) {
	interval := time.Duration(f.cfg.NewsIntervalSec) * time.Second
	if interval < 60*time.Second {
		interval = 2 * time.Minute
	}
	f.pollNews(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.pollNews(ctx)
		}
	}
}

func (f *FinnhubCollector) pollNews(ctx context.Context) {
	st, _ := f.store.GetSourceState(ctx, "finnhub_news")
	isFirstRun := st == nil || st.LastSuccessAt == 0

	endpoint := "https://finnhub.io/api/v1/news?category=general"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set("X-Finnhub-Token", f.cfg.APIKey)
	resp, err := f.httpClient.Do(req)
	if err != nil {
		_, _ = f.store.UpsertSourceError(ctx, "finnhub_news", "json", redactSecret(err.Error(), f.cfg.APIKey))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		_, _ = f.store.UpsertSourceError(ctx, "finnhub_news", "json", fmt.Sprintf("http %d", resp.StatusCode))
		return
	}
	var news []struct {
		ID       int64  `json:"id"`
		Headline string `json:"headline"`
		Summary  string `json:"summary"`
		URL      string `json:"url"`
		Datetime int64  `json:"datetime"`
		Related  string `json:"related"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&news); err != nil {
		_, _ = f.store.UpsertSourceError(ctx, "finnhub_news", "json", err.Error())
		return
	}
	limit := 25
	if len(news) < limit {
		limit = len(news)
	}
	watchSet := f.customSymbolSet()
	items := make([]model.RawItem, 0, limit)
	for _, n := range news[:limit] {
		if len(watchSet) > 0 && strings.TrimSpace(n.Related) != "" {
			matched := false
			for _, tok := range strings.Split(n.Related, ",") {
				if watchSet[strings.ToUpper(strings.TrimSpace(tok))] {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		items = append(items, model.RawItem{
			SourceName:   "finnhub:news",
			SourceType:   "json",
			ExternalID:   fmt.Sprintf("fhnews:%d", n.ID),
			Title:        n.Headline,
			Summary:      n.Summary,
			URL:          n.URL,
			PublishedAt:  n.Datetime,
			CategoryHint: "finance",
			IsBaseline:   isFirstRun,
		})
	}
	if len(items) > 0 {
		f.handler(ctx, items)
	}
	_ = f.store.UpsertSourceSuccess(ctx, "finnhub_news", "json", "", "", "")
}
