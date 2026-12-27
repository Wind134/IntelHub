package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"intel-hub/internal/api"
	"intel-hub/internal/authguard"
	"intel-hub/internal/capital"
	"intel-hub/internal/collector"
	"intel-hub/internal/config"
	"intel-hub/internal/diag"
	"intel-hub/internal/ha"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/model"
	"intel-hub/internal/notifier"
	"intel-hub/internal/pipeline"
	"intel-hub/internal/quant"
	"intel-hub/internal/scorer"
	"intel-hub/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "serve":
		runServe(args)
	case "query":
		runQuery(args)
	case "migrate-hermes":
		runMigrateHermes(args)
	case "backup":
		runBackup(args)
	case "budget":
		runBudget(args)
	case "test-push":
		runTestPush(args)
	case "ha-arbiter":
		runHAArbiter(args)
	case "ha-failback":
		runHAFailback(args)
	case "ha-status":
		runHAStatus(args)
	case "ha-sync":
		runHASync(args)
	case "ha-sync-recv":
		runHASyncRecv(args)
	case "sync-capital":
		runSyncCapital(args)
	case "backfill-embeddings":
		runBackfillEmbeddings(args)
	case "dedup-eval":
		runDedupEval(args)
	case "edge-worker":
		runEdgeWorker(args)
	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`intel-hub — 全天候多领域突发情报中枢 (Golang + SQLite)

Usage:
  intel-hub serve [--config path] [--role primary|standby]  启动服务
  intel-hub ha-arbiter [--config path]                      备节点运行双路探活与自动接管仲裁器
  intel-hub ha-failback [--config path] [--dry-run]         主节点恢复后执行数据同步与安全回切
  intel-hub ha-status [--config path]                       查看当前 HA 状态与双路探活结果
  intel-hub ha-sync [--config path]                         主节点生成在线快照并通过 SSH 块级增量同步至备节点
  intel-hub ha-sync-recv [--out path]                       备节点接收块级增量并原子校验落盘
  intel-hub sync-capital [--config path] [--market cn|hk|us|all] 手动触发一次三地资金流向同步与官方核验
  intel-hub query <subcmd> [flags]              Hermes / 运维免依赖只读查库工具
      recent [--hours 24] [--min-score 5]       列出近期高价值突发事件
      event <EVT-CODE>                          查看指定事件全文、核验状态与追问记录
      search <keywords> [--days 90] [--limit 20] CJK+FTS5 全量历史检索
      entity <NAME> [--limit 20]                查看单一实体的历史演进时间轴
      digest-pending                            输出今日待汇总的 5~7 分次级情报
      digest-ack                                标记已汇总进每日内参
      save-digest --title "..." [--date YYYY-MM-DD] (从 stdin 读取 Markdown 存入 daily_digests)
      stats                                     查看系统状态与历史库统计
  intel-hub migrate-hermes [--watcher-dir path] 导入 ~/.hermes/watcher-state/*.json 历史水位线
  intel-hub backup [--out path]                 执行 SQLite VACUUM INTO 一致性热备快照
  intel-hub budget                              查看当月低成本 API 账单与 $3 熔断进度
  intel-hub test-push [--score 9]               生成一条测试突发事件，验证 WS/FCM/飞书通知
  intel-hub backfill-embeddings [--days 3] [--limit 500] 批量补齐历史事件语义向量
  intel-hub dedup-eval [--db path] [--days 7] [--judge]  在历史数据上只读回放评测语义去重阈值
  intel-hub edge-worker [--config path] [--hub-url url] [--region cn] 启动区域边缘采集进程（上报至主节点）`)
}

func loadConfigAndStore(cfgPath string) (*config.Config, *store.Store) {
	if cfgPath == "" {
		if envCfg := os.Getenv("INTEL_CONFIG"); envCfg != "" {
			cfgPath = envCfg
		} else {
			defaultPath := "~/.hermes/intel/config.yaml"
			if home, err := os.UserHomeDir(); err == nil {
				candidate := filepath.Join(home, ".hermes", "intel", "config.yaml")
				if _, err := os.Stat(candidate); err == nil {
					cfgPath = defaultPath
				}
			}
		}
	}
	cfg, err := config.Load(cfgPath, "~/.hermes/.env", "~/.hermes/intel/.env")
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	st, err := store.Open(cfg.Server.DBPath)
	if err != nil {
		log.Fatalf("open sqlite store (%s) failed: %v", cfg.Server.DBPath, err)
	}
	return cfg, st
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "path to config.yaml")
	roleFlag := fs.String("role", "", "override node role (primary|standby)")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	if strings.TrimSpace(*roleFlag) != "" {
		cfg.HA.Role = strings.TrimSpace(*roleFlag)
	}

	var st *store.Store
	if cfg.IsStandby() {
		st, err = store.OpenReadOnly(cfg.Server.DBPath)
	} else {
		st, err = store.Open(cfg.Server.DBPath)
	}
	if err != nil {
		log.Fatalf("open sqlite failed: %v", err)
	}
	defer st.Close()

	if !cfg.IsStandby() && !st.IsReadOnly() && cfg.Server.DBPath != "" && cfg.Server.DBPath != ":memory:" {
		dl := diag.InitDefault(filepath.Join(filepath.Dir(cfg.Server.DBPath), "logs"))
		defer dl.Close()
	}

	pipeline.SetArticleSECUserAgent(cfg.Server.SECUserAgent)
	hub := api.NewHub()
	llm := scorer.NewClient(cfg.LLM)
	if !st.IsReadOnly() {
		llm.SetUsageHook(func(rec model.LLMUsageRecord) {
			_ = st.RecordLLMUsage(context.Background(), rec)
		})
	}
	if saved, err := st.GetSetting(context.Background(), "llm_model_config"); err == nil && saved != "" {
		var sel model.ModelSelection
		if err := json.Unmarshal([]byte(saved), &sel); err == nil {
			llm.UpdateSelection(sel)
			log.Printf("[intel-hub] restored isolated LLM model selection from SQLite: provider=%s fast=%s fallback=%s strong=%s",
				sel.Provider, sel.FastModel, sel.FallbackModel, sel.StrongModel)
		}
	}
	enricher := pipeline.NewEnricher(cfg.Search, st)
	var feishu *notifier.FeishuNotifier
	var fcm *notifier.FCMNotifier
	if cfg.IsStandby() {
		log.Printf("[intel-hub] standby mode: external push notifications disabled")
	} else {
		feishu = notifier.NewFeishuNotifier(cfg.Notify)
		fcm, err = notifier.NewFCMNotifier(cfg.Notify.FCMServiceAccountPath, cfg.Notify.FCMProjectID)
		if err != nil {
			log.Printf("[fcm] disabled due to init error: %v", err)
		} else if fcm.Enabled() {
			log.Printf("[fcm] HTTP v1 high-priority push enabled (project=%s)", fcm.ProjectID())
		}
	}

	sharedAuthLimiter := authguard.NewLoginLimiter()
	srv := api.NewServer(cfg, st, hub, llm, enricher, feishu, fcm)
	srv.SetAuthLimiter(sharedAuthLimiter)
	if savedPolicy, err := st.GetSetting(context.Background(), "notification_policy"); err == nil && savedPolicy != "" {
		var p model.NotificationPolicy
		if err := json.Unmarshal([]byte(savedPolicy), &p); err == nil {
			srv.SetNotificationPolicy(p)
			log.Printf("[intel-hub] restored notification policy from SQLite: min_score=%d categories=%v feishu=%v daily_digest=%v",
				p.MinPushScore, p.Categories, p.EnableFeishu, p.EnableDailyDigest)
		}
	}
	if savedBudget, err := st.GetSetting(context.Background(), "budget_policy"); err == nil && savedBudget != "" {
		var bp model.BudgetPolicy
		if err := json.Unmarshal([]byte(savedBudget), &bp); err == nil {
			srv.SetBudgetPolicy(bp)
			log.Printf("[intel-hub] restored budget policy from SQLite: enabled=%v monthly_cap=%.2f twitter_cap=%.2f enforce_llm=%v",
				bp.Enabled, bp.MonthlyCapUSD, bp.TwitterCapUSD, bp.EnforceOnLLM)
		}
	}
	engine := pipeline.NewEngine(cfg, st, llm, enricher, srv)
	if !st.IsReadOnly() && engine.Embedder() != nil {
		engine.Embedder().SetUsageHook(func(rec model.LLMUsageRecord) {
			_ = st.RecordLLMUsage(context.Background(), rec)
		})
	}
	if !st.IsReadOnly() {
		budgetGuard := func(bctx context.Context, scene string) error {
			bp := srv.GetBudgetPolicy()
			if !bp.Enabled || !bp.EnforceOnLLM || bp.MonthlyCapUSD <= 0 {
				return nil
			}
			budget, berr := st.GetMonthlyBudget(bctx, bp.MonthlyCapUSD)
			if berr == nil && budget.Tripped {
				return fmt.Errorf("%w (%s: $%.2f >= $%.2f，本月 API 预算已达上限，已触发熔断保护)",
					scorer.ErrBudgetExceeded, scene, budget.TotalUSD, bp.MonthlyCapUSD)
			}
			return nil
		}
		llm.SetBudgetGuard(budgetGuard)
		if engine.Embedder() != nil {
			engine.Embedder().SetBudgetGuard(budgetGuard)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	capRepo := capital.NewRepo(st)
	var (
		capEngine      *capital.Engine
		feedPoller     *collector.FeedPoller
		twCollector    *collector.TwitterAPICollector
		fhCollector    *collector.FinnhubCollector
		syncStockWatch func(context.Context)
		bgWG           sync.WaitGroup
	)
	if cfg.IsStandby() {
		log.Printf("[intel-hub] standby read-only mode enabled (collectors, migrations, and writes disabled; node=%s)", cfg.EffectiveNodeID())
		capEngine = capital.NewEngine(capRepo, "", "")
	} else {
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			srv.PruneOldArticlesOnce(pctx)
		}()

		warmed := engine.WarmupVectors(ctx)
		if cfg.Filters.SemanticDedup.IsEnabled() {
			log.Printf("[semantic-dedup] ready (model=%s dims=%d cached=%d high=%.2f gray=%.2f notify=%s)",
				engine.Embedder().Model(), engine.Embedder().Dims(), warmed,
				cfg.Filters.SemanticDedup.HighSimThreshold, cfg.Filters.SemanticDedup.GraySimThreshold,
				cfg.Filters.SemanticDedup.NormalizedUpdateNotifyMode())
		}
		// Start collectors only on primary active node
		srv.SetRawItemIngestor(engine.ProcessBatch)
		feedPoller = collector.NewFeedPoller(cfg.Feeds, st, engine.ProcessBatch)
		feedPoller.SetSECUserAgent(cfg.Server.SECUserAgent)
		feedPoller.SetRegionMode(cfg.NormalizedRegion(), false, func(region string) bool {
			return srv.IsEdgeRegionActive(region, 10*time.Minute)
		})
		feedPoller.Start(ctx)

		twCollector = collector.NewTwitterAPICollector(cfg.TwitterAPI, cfg.Budget, st, engine.ProcessBatch)
		twCollector.SetBudgetPolicyFunc(srv.GetBudgetPolicy)
		twCollector.Start(ctx)

		fhCollector = collector.NewFinnhubCollector(cfg.Finnhub, st, engine.ProcessBatch)
		syncStockWatch = func(sctx context.Context) {
			feedPoller.InvalidateStockWatchCache()
			items, err := st.ListStockWatchlist(sctx)
			if err != nil {
				return
			}
			var usSyms []string
			for _, it := range items {
				m, sym := model.NormalizeStockSymbol(it.Market, it.Symbol)
				if m == "us" && sym != "" {
					usSyms = append(usSyms, sym)
				}
			}
			fhCollector.SetCustomSymbols(usSyms)
		}
		syncStockWatch(ctx)
		srv.SetOnStockWatchlistChanged(syncStockWatch)
		fhCollector.Start(ctx)

		// Daily maintenance loop: 21:00 UTC+8 executive digest + 03:30 UTC+8 backup & fingerprint prune.
		bgWG.Add(1)
		go func() {
			defer bgWG.Done()
			runMaintenanceLoop(ctx, cfg, st, srv)
		}()

		// Capital Flow Web Dashboard (dedicated 127.0.0.1:8788 listener sharing SQLite WAL & encrypted auth)
		if err := capRepo.Migrate(); err != nil {
			log.Fatalf("capital migrate failed: %v", err)
		}
		capEngine = capital.NewEngine(capRepo, cfg.Server.TushareToken, cfg.Server.SECUserAgent)
		capEngine.SetRegion(cfg.NormalizedRegion())
		capEngine.SetAlertSink(func(ctx context.Context, ev *model.IntelEvent) {
			saved, err := st.InsertEvent(ctx, ev)
			if err != nil || saved == nil {
				return
			}
			srv.OnEventCreated(ctx, saved)
		})
		capEngine.Start(ctx)
	}
	srv.SetCapitalEngine(capEngine)

	cal := market.NewCalendar()
	market.LoadDefaultHolidays(cal)
	fg := market.NewFreshnessGuard(cal)
	barStore := market.NewBarStore(market.DefaultRingCapacity, cal)
	ledRepo := ledger.NewRepo(st)
	if !cfg.IsStandby() && !st.IsReadOnly() {
		if err := ledRepo.Migrate(); err != nil {
			log.Fatalf("quant ledger migrate failed: %v", err)
		}
	}
	quantGw := quant.NewGateway(srv.QuantService(), ledRepo, fg, barStore, cal)
	quantConnectors := quant.NewConnectorManager(st, quantGw, srv.QuantService(), cfg.Server.APIToken)
	quantConnectors.LoadAndApply(ctx)
	srv.SetQuantConnectors(quantConnectors)
	if cfg.IsStandby() {
		quantGw.SetHASafeMode(true, "node configured as standby read-only")
	} else if strings.TrimSpace(cfg.HA.StateFile) != "" {
		if haSt, herr := ha.NewJSONStateRepo(cfg.HA.StateFile).Load(); herr == nil && haSt.Phase == model.PhaseStandbyActive {
			quantGw.SetHASafeMode(true, "HA arbiter state is standby_active")
		}
	}
	srv.SetQuantGateway(quantGw)
	reconciler := quant.NewReconciler(quantGw, quant.DefaultReconcileInterval, func(rctx context.Context, res ledger.ReconcileResult) {
		if st.IsReadOnly() {
			return
		}
		ev := &model.IntelEvent{
			EventCode:      fmt.Sprintf("RECONCILE-%s-%d", res.AccountID, res.CheckedAt),
			SourceName:     "quant-reconciler",
			Category:       "finance",
			RawTitle:       fmt.Sprintf("Quant Reconcile Drift Frozen: %s", res.AccountID),
			ZhTitle:        fmt.Sprintf("量化账户对账偏差冻结：%s", res.AccountID),
			Summary:        res.DriftSummary,
			ImpactAnalysis: "本地影子账本与经纪商实时回报存在偏差，系统已自动冻结该账户开仓权限，请核查后解除。",
			CanonicalURL:   fmt.Sprintf("quant://reconcile/%s/%d", res.AccountID, res.CheckedAt),
			Score:          9,
			Tier:           "P1_CRITICAL",
			PushStatus:     "pending",
			PublishedAt:    res.CheckedAt,
			CreatedAt:      res.CheckedAt,
			UpdatedAt:      res.CheckedAt,
		}
		if saved, ierr := st.InsertEvent(rctx, ev); ierr == nil && saved != nil {
			srv.OnEventCreated(rctx, saved)
		}
	})
	srv.SetQuantReconciler(reconciler)
	extraQuantSyms := func(sctx context.Context) []string {
		return collectQuantWatchlistSymbols(sctx, st, capRepo)
	}
	barFeeder := quant.NewBarFeeder(quantGw)
	barFeeder.SetRegion(cfg.NormalizedRegion())
	barFeeder.SetTushareToken(cfg.Server.TushareToken)
	barFeeder.SetExtraSymbolsProvider(extraQuantSyms)
	quantConnectors.SetSymbolsProvider(barFeeder.ActiveSymbols)
	srv.SetBarFeeder(barFeeder)
	cryptoWeatherSvc := quant.NewCryptoWeatherService(extraQuantSyms, func(nctx context.Context) []quant.WeatherNewsItem {
		if st == nil {
			return nil
		}
		cutoff := time.Now().Add(-12 * time.Hour).Unix()
		evs, err := st.ListEvents(nctx, model.EventFilter{FromTS: cutoff, MinScore: 7, Limit: 60})
		if err != nil {
			return nil
		}
		out := make([]quant.WeatherNewsItem, 0, len(evs))
		for _, ev := range evs {
			title := strings.TrimSpace(ev.ZhTitle)
			if title == "" {
				title = strings.TrimSpace(ev.RawTitle)
			}
			out = append(out, quant.WeatherNewsItem{
				Title:       title,
				Summary:     ev.Summary,
				Score:       ev.Score,
				PublishedAt: ev.PublishedAt,
				CreatedAt:   ev.CreatedAt,
			})
		}
		return out
	})
	srv.SetCryptoWeatherService(cryptoWeatherSvc)
	etfRotationSvc := quant.NewETFRotationService(st)
	etfRotationSvc.SetTushareToken(cfg.Server.TushareToken)
	srv.SetETFRotationService(etfRotationSvc)
	strategyRunner := quant.NewStrategyRunner(quantGw, quant.DefaultRunnerInterval, func(it ledger.OrderIntent) {
		srv.BroadcastQuantIntent(it)
	})
	strategyRunner.SetExtraSymbolsProvider(extraQuantSyms)
	loadDailyBars := func(dctx context.Context, sym string) []market.Bar {
		bctx, cancel := context.WithTimeout(dctx, 8*time.Second)
		defer cancel()
		bars, err := barFeeder.GetChartBars(bctx, sym, "1d", 60)
		if err != nil {
			return nil
		}
		return bars
	}
	strategyRunner.SetDailyBarsProvider(loadDailyBars)
	var (
		catalystMu      sync.Mutex
		catalystCacheAt time.Time
		catalystBlobs   []string
	)
	strategyRunner.SetFactorProvider(func(fctx context.Context, symbol string, mkt market.Market, sctx *quant.StrategyContext) {
		if mkt == market.MarketCrypto && cryptoWeatherSvc != nil {
			if ws, ok := cryptoWeatherSvc.CachedSnapshot(); ok {
				sctx.FngAvailable = ws.FngAvailable
				sctx.FngValue = ws.FngValue
				sctx.FngChange5D = ws.FngChange5D
				for i := range ws.Items {
					if strings.EqualFold(ws.Items[i].Symbol, symbol) {
						cp := ws.Items[i]
						sctx.CryptoWeather = &cp
						break
					}
				}
			}
		}
		if mkt == market.MarketCrypto && capRepo != nil {
			if snaps, err := capRepo.ListCryptoSnapshots(fctx); err == nil {
				parts := strings.Split(strings.TrimPrefix(symbol, "CRYPTO:"), "/")
				base := strings.ToUpper(parts[0])
				for _, sn := range snaps {
					if strings.ToUpper(sn.Symbol) == base {
						sctx.HasCryptoFunding = true
						sctx.CryptoFundingAnnual = sn.OKXFundingAnnual
						sctx.CryptoTakerNetUSD = sn.OKXTakerNetUSD
						break
					}
				}
			}
		}
		if mkt == market.MarketCN && etfRotationSvc != nil {
			if es, ok := etfRotationSvc.CachedSnapshot(); ok {
				cp := es
				sctx.ETFRotation = &cp
			}
		}
		if mkt == market.MarketCN && capRepo != nil {
			if sums, err := capRepo.ListCNETFSummaries(fctx); err == nil && len(sums) > 0 {
				var net float64
				for _, sm := range sums {
					net += sm.Flow1DYi
				}
				sctx.HasCapitalFlow = true
				sctx.CapitalFlowNet = net
			}
		}
		if mkt == market.MarketHK && capRepo != nil {
			if rows, _, err := capRepo.ListLatestHKSouthbound(fctx, 50); err == nil && len(rows) > 0 {
				code := strings.TrimSuffix(strings.TrimPrefix(symbol, "HK:"), ".HK")
				var matched, total float64
				var found bool
				for _, rw := range rows {
					val := rw.ShareDelta * rw.VWAPHKD
					total += val
					if strings.TrimLeft(rw.Code, "0") == strings.TrimLeft(code, "0") && code != "" {
						matched = val
						found = true
					}
				}
				sctx.HasCapitalFlow = true
				if found {
					sctx.CapitalFlowNet = matched
				} else {
					sctx.CapitalFlowNet = total
				}
			}
		}
		if st != nil {
			catalystMu.Lock()
			if time.Since(catalystCacheAt) > 30*time.Second {
				cutoff := time.Now().Add(-48 * time.Hour).Unix()
				blobs := make([]string, 0, 16)
				if evs, err := st.ListEvents(fctx, model.EventFilter{Categories: []string{"finance"}, FromTS: cutoff, MinScore: 8, Limit: 30}); err == nil {
					for _, ev := range evs {
						blobs = append(blobs, strings.ToUpper(ev.RawTitle+" "+ev.ZhTitle+" "+ev.Summary))
					}
				}
				catalystBlobs = blobs
				catalystCacheAt = time.Now()
			}
			blobs := catalystBlobs
			catalystMu.Unlock()
			upperSym := strings.ToUpper(symbol)
			parts := strings.Split(upperSym, ":")
			codePart := parts[len(parts)-1]
			if dot := strings.IndexAny(codePart, "./"); dot > 0 {
				codePart = codePart[:dot]
			}
			if len(codePart) >= 2 && len(blobs) > 0 {
				if re, rerr := regexp.Compile(`\b` + regexp.QuoteMeta(codePart) + `\b`); rerr == nil {
					for _, blob := range blobs {
						if re.MatchString(blob) {
							sctx.HasFirsthandCatalyst = true
							break
						}
					}
				}
			}
		}
	})
	srv.SetStrategyRunner(strategyRunner)
	srv.SetSymbolLookup(quant.NewSymbolLookupService())
	if !cfg.IsStandby() && !st.IsReadOnly() {
		if syncStockWatch != nil {
			baseSync := syncStockWatch
			srv.SetOnStockWatchlistChanged(func(sctx context.Context) {
				baseSync(sctx)
				go func() {
					wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
					defer cancel()
					barFeeder.WarmAll(wctx)
				}()
			})
		}
		reconciler.Start(ctx)
		barFeeder.Start(ctx)
		strategyRunner.Start(ctx)
		go func() {
			var wg sync.WaitGroup
			warmSnapshots := func(parent context.Context) {
				wg.Add(2)
				go func() {
					defer wg.Done()
					cctx, cancel := context.WithTimeout(parent, 20*time.Second)
					_ = cryptoWeatherSvc.Snapshot(cctx, false)
					cancel()
				}()
				go func() {
					defer wg.Done()
					ectx, cancel := context.WithTimeout(parent, 25*time.Second)
					_ = etfRotationSvc.Snapshot(ectx, false)
					cancel()
				}()
				wg.Wait()
			}
			warmSnapshots(ctx)
			ticker := time.NewTicker(12 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					warmSnapshots(ctx)
				}
			}
		}()
		quant.StartClosedLoopSchedulers(ctx, quantGw, loadDailyBars, func(rep ledger.EODReport) {
			ev := &model.IntelEvent{
				EventCode:      fmt.Sprintf("EOD-PM-%s-%s", rep.AccountID, rep.ReportDate),
				SourceName:     "quant-eod",
				Category:       "finance",
				RawTitle:       fmt.Sprintf("Quant EOD Postmortem Required: %s (%s)", rep.AccountID, rep.ReportDate),
				ZhTitle:        fmt.Sprintf("量化日终复盘提醒：%s（%s）", rep.AccountID, rep.ReportDate),
				Summary:        rep.SummaryText,
				ImpactAnalysis: "账户触发连续止损或单日显著回撤阈值，请检查持仓与策略参数。",
				CanonicalURL:   fmt.Sprintf("quant://eod/%s/%s", rep.AccountID, rep.ReportDate),
				Score:          8,
				Tier:           "P1_HIGH",
				PushStatus:     "pending",
				PublishedAt:    rep.CreatedAt,
				CreatedAt:      rep.CreatedAt,
				UpdatedAt:      rep.CreatedAt,
			}
			if saved, ierr := st.InsertEvent(ctx, ev); ierr == nil && saved != nil {
				srv.OnEventCreated(ctx, saved)
			}
		})
		if strings.TrimSpace(cfg.HA.StateFile) != "" {
			stateRepo := ha.NewJSONStateRepo(cfg.HA.StateFile)
			var lastPhase string
			if initSt, ierr := stateRepo.Load(); ierr == nil {
				lastPhase = string(initSt.Phase)
			}
			go func() {
				t := time.NewTicker(10 * time.Second)
				defer t.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-t.C:
						if haSt, herr := stateRepo.Load(); herr == nil {
							curPhase := string(haSt.Phase)
							if haSt.Phase == model.PhaseStandbyActive && lastPhase != curPhase {
								quantGw.SetHASafeMode(true, "HA arbiter state switched to standby_active")
							}
							lastPhase = curPhase
						}
					}
				}
			}()
		}
	}
	var capSrv *http.Server
	if strings.TrimSpace(cfg.Server.CapitalWebAddr) != "" {
		capWeb := capital.NewWebServer(cfg, st, capEngine)
		capWeb.SetAuthLimiter(sharedAuthLimiter)
		capWeb.SetOnSessionRevoked(srv.RevokeSessionRealtime)
		capSrv = &http.Server{
			Addr:              cfg.Server.CapitalWebAddr,
			Handler:           capWeb.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		go func() {
			log.Printf("[capital-web] listening on http://%s (strict login gate enabled)", cfg.Server.CapitalWebAddr)
			if err := capSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("[capital-web] server error: %v", err)
			}
		}()
	}

	var haProbeSrv *http.Server
	if !cfg.IsStandby() && strings.TrimSpace(cfg.HA.ProbeListenAddr) != "" {
		probeSrv := ha.NewProbeServer(cfg, st)
		haProbeSrv = &http.Server{
			Addr:              cfg.HA.ProbeListenAddr,
			Handler:           probeSrv.Handler(),
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       30 * time.Second,
		}
		go func() {
			log.Printf("[ha-probe] listening on http://%s/internal/ha/health", cfg.HA.ProbeListenAddr)
			if err := haProbeSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("[ha-probe] server error: %v", err)
			}
		}()
	}

	httpSrv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("[intel-hub] listening on http://%s (role=%s, node=%s, region=%s, db=%s, feeds=%d, twitter=%v, finnhub=%v)",
			cfg.Server.ListenAddr, cfg.NormalizedRole(), cfg.EffectiveNodeID(), cfg.NormalizedRegion(), cfg.Server.DBPath, len(cfg.Feeds), cfg.TwitterAPI.Enabled, cfg.Finnhub.Enabled)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server failed: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("[intel-hub] shutting down gracefully...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	if capSrv != nil {
		_ = capSrv.Shutdown(shutCtx)
	}
	if haProbeSrv != nil {
		_ = haProbeSrv.Shutdown(shutCtx)
	}

	drainDone := make(chan struct{})
	go func() {
		if feedPoller != nil {
			feedPoller.Wait()
		}
		if twCollector != nil {
			twCollector.Wait()
		}
		if fhCollector != nil {
			fhCollector.Wait()
		}
		if capEngine != nil {
			capEngine.Wait()
		}
		engine.Wait()
		srv.Wait()
		bgWG.Wait()
		close(drainDone)
	}()
	select {
	case <-drainDone:
		log.Println("[intel-hub] all background tasks drained cleanly")
	case <-time.After(6 * time.Second):
		log.Println("[intel-hub] background task drain timed out after 6s; closing store")
	}
}

func runMaintenanceLoop(ctx context.Context, cfg *config.Config, st *store.Store, srv *api.Server) {
	shanghai := time.FixedZone("Asia/Shanghai", 8*3600)
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	lastBackupDay := ""
	lastDigestDay := ""

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now().In(shanghai)
			today := now.Format("2006-01-02")

			// Daily 21:00 UTC+8 automated executive digest
			if now.Hour() == 21 && lastDigestDay != today {
				policy := srv.GetNotificationPolicy()
				if policy.EnableDailyDigest {
					dctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
					if _, err := srv.GenerateTodayDigest(dctx); err != nil {
						log.Printf("[maint] daily digest skipped/error: %v", err)
					} else {
						lastDigestDay = today
					}
					cancel()
				}
			}

			if now.Hour() == 3 && now.Minute() >= 30 && lastBackupDay != today {
				lastBackupDay = today
				if deleted, err := st.PruneOldFingerprints(ctx, 7); err == nil {
					log.Printf("[maint] pruned %d expired dedup fingerprints", deleted)
				}
				if deleted, err := st.PruneOldEmbeddings(ctx, cfg.Filters.SemanticDedup.RetentionDays); err == nil && deleted > 0 {
					log.Printf("[maint] pruned %d expired event embeddings", deleted)
				}
				if cfg.Server.BackupDir != "" {
					snap := filepath.Join(cfg.Server.BackupDir, fmt.Sprintf("intel_hub_%s.db", now.Format("20060102")))
					if err := st.BackupToFile(ctx, snap); err != nil {
						log.Printf("[maint] backup failed: %v", err)
					} else {
						log.Printf("[maint] hot snapshot created: %s", snap)
					}
				}
			}
		}
	}
}

func runQuery(args []string) {
	if len(args) == 0 {
		printUsage()
		os.Exit(1)
	}
	sub := args[0]
	subArgs := args[1:]

	fs := flag.NewFlagSet("query-"+sub, flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	hours := fs.Int("hours", 24, "lookback hours")
	days := fs.Int("days", 0, "lookback days (0=all history)")
	minScore := fs.Int("min-score", 5, "minimum score")
	limit := fs.Int("limit", 20, "max results")
	title := fs.String("title", "今日情报内参", "digest title")
	dateStr := fs.String("date", "", "digest date YYYY-MM-DD")
	_ = fs.Parse(subArgs)

	cfg, st := loadConfigAndStore(*cfgPath)
	defer st.Close()
	ctx := context.Background()

	switch sub {
	case "recent":
		fromTS := time.Now().Add(-time.Duration(*hours) * time.Hour).Unix()
		items, err := st.ListEvents(ctx, model.EventFilter{FromTS: fromTS, MinScore: *minScore, Limit: *limit})
		mustJSON(items, err)
	case "event":
		if fs.NArg() < 1 {
			log.Fatal("usage: intel-hub query event <EVT-CODE>")
		}
		ev, err := st.GetEventByCode(ctx, fs.Arg(0))
		if err != nil {
			log.Fatalf("event not found: %v", err)
		}
		threads, _ := st.GetEventThreads(ctx, ev.ID)
		mustJSON(map[string]any{"event": ev, "threads": threads}, nil)
	case "search":
		if fs.NArg() < 1 {
			log.Fatal("usage: intel-hub query search <keywords>")
		}
		var fromTS int64
		if *days > 0 {
			fromTS = time.Now().Add(-time.Duration(*days) * 24 * time.Hour).Unix()
		}
		items, err := st.ListEvents(ctx, model.EventFilter{
			Query:  strings.Join(fs.Args(), " "),
			FromTS: fromTS,
			Sort:   "relevance",
			Limit:  *limit,
		})
		mustJSON(items, err)
	case "entity":
		if fs.NArg() < 1 {
			log.Fatal("usage: intel-hub query entity <NAME>")
		}
		items, err := st.GetEntityTimeline(ctx, fs.Arg(0), 0, 0, *limit)
		mustJSON(items, err)
	case "digest-pending":
		items, err := st.PendingDigestItems(ctx)
		mustJSON(items, err)
	case "digest-ack":
		n, err := st.AckDigestItems(ctx, time.Now().Unix())
		mustJSON(map[string]any{"acked": n}, err)
	case "save-digest":
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			log.Fatal(err)
		}
		pending, _ := st.PendingDigestItems(ctx)
		err = st.SaveDailyDigest(ctx, model.DailyDigest{
			DigestDate: *dateStr,
			Title:      *title,
			ContentMD:  string(raw),
			EventCount: len(pending),
		})
		if err == nil {
			_, _ = st.AckDigestItems(ctx, time.Now().Unix())
		}
		mustJSON(map[string]any{"ok": err == nil, "events_included": len(pending)}, err)
	case "stats":
		ov, err := st.GetSystemOverview(ctx, cfg.Budget.MonthlyCapUSD, 0)
		mustJSON(ov, err)
	default:
		printUsage()
		os.Exit(1)
	}
}

func runMigrateHermes(args []string) {
	fs := flag.NewFlagSet("migrate-hermes", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	watcherDir := fs.String("watcher-dir", "", "path to ~/.hermes/watcher-state")
	_ = fs.Parse(args)

	_, st := loadConfigAndStore(*cfgPath)
	defer st.Close()

	dir := *watcherDir
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".hermes", "watcher-state")
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Fatalf("read watcher-state dir %s: %v", dir, err)
	}

	ctx := context.Background()
	totalIDs := 0
	totalFiles := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		feedName := strings.TrimSuffix(entry.Name(), ".json")
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var state struct {
			SeenIDs []string `json:"seen_ids"`
		}
		if err := json.Unmarshal(raw, &state); err != nil {
			continue
		}
		for _, id := range state.SeenIDs {
			uid := pipeline.SHA256Hex(feedName + ":" + strings.TrimSpace(id))
			urlHash := ""
			if strings.HasPrefix(id, "http") {
				urlHash = pipeline.SHA256Hex(pipeline.CanonicalizeURL(id))
			}
			_ = st.RecordFingerprintOnly(ctx, uid, urlHash, 0, "[migrated] "+feedName)
			totalIDs++
		}
		_ = st.UpsertSourceSuccess(ctx, feedName, "rss", "", "", "")
		totalFiles++
	}
	fmt.Printf("Migrated %d historical watermark IDs from %d feeds in %s\n", totalIDs, totalFiles, dir)
}

func runBackup(args []string) {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	out := fs.String("out", "", "destination snapshot path")
	_ = fs.Parse(args)

	cfg, st := loadConfigAndStore(*cfgPath)
	defer st.Close()

	dest := *out
	if dest == "" {
		shanghai := time.FixedZone("Asia/Shanghai", 8*3600)
		dest = filepath.Join(cfg.Server.BackupDir, fmt.Sprintf("intel_hub_%s.db", time.Now().In(shanghai).Format("20060102_150405")))
	}
	if err := st.BackupToFile(context.Background(), dest); err != nil {
		log.Fatalf("backup failed: %v", err)
	}
	fmt.Println(dest)
}

func runBudget(args []string) {
	fs := flag.NewFlagSet("budget", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	_ = fs.Parse(args)

	cfg, st := loadConfigAndStore(*cfgPath)
	defer st.Close()

	summary, err := st.GetMonthlyBudget(context.Background(), cfg.Budget.MonthlyCapUSD)
	mustJSON(summary, err)
}

func runTestPush(args []string) {
	fs := flag.NewFlagSet("test-push", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	score := fs.Int("score", 9, "test score 1-10")
	_ = fs.Parse(args)

	cfg, st := loadConfigAndStore(*cfgPath)
	defer st.Close()
	ctx := context.Background()

	ev, err := st.InsertEvent(ctx, &model.IntelEvent{
		SourceName:         "test:manual",
		Category:           "ai",
		RawTitle:           "[Test Alert] IntelHub Native Notification & Historical Sync Check",
		ZhTitle:            "【联调测试】全天候突发情报中枢通知链路畅通",
		Summary:            "这是一条手动触发的端到端测试突发事件，用于验证 Windows 原生 Toast、Android 锁屏通知、飞书卡片及历史库 FTS5 检索。",
		ImpactAnalysis:     "系统运行正常，可直接在详情页测试流式 AI 追问与星标同步。",
		CanonicalURL:       "https://github.com",
		Entities:           []string{"INTELHUB", "NVDA", "OPENAI"},
		Score:              *score,
		PushStatus:         "pushed",
		VerificationStatus: "confirmed",
		VerificationNote:   "人工联调测试事件，无需二次核验。",
		PublishedAt:        time.Now().Unix(),
	})
	if err != nil {
		log.Fatalf("insert test event: %v", err)
	}
	feishu := notifier.NewFeishuNotifier(cfg.Notify)
	if feishu.Enabled() {
		if msgID, err := feishu.SendEventCard(ctx, ev); err != nil {
			log.Printf("[feishu] error: %v", err)
		} else if msgID != "" {
			_ = st.SetFeishuMessageID(ctx, ev.ID, msgID)
		}
	}
	mustJSON(ev, nil)
}

func buildHADeps(cfg *config.Config) (ha.ArbiterDeps, *ha.HTTPProber, *ha.SSHFencer, *ha.SystemdController, ha.DNSUpdater, *notifier.FeishuNotifier, *ha.JSONStateRepo) {
	timeout := time.Duration(cfg.HA.ProbeTimeoutSec) * time.Second
	prober := ha.NewHTTPProber(timeout)
	fencer := ha.NewSSHFencer(
		cfg.HA.PrimarySSHHost,
		cfg.HA.PrimarySSHUser,
		cfg.HA.PrimarySSHPort,
		cfg.HA.PrimaryServiceName,
		cfg.HA.PrimaryLitestreamSvc,
	)
	restorer := ha.NewLitestreamRestorer(
		cfg.HA.LitestreamBin,
		cfg.HA.StandbyLitestreamDir,
		cfg.HA.StandbyDBPath,
		cfg.HA.StandbyBackupDir,
	)
	services := ha.NewSystemdController()
	cfUpdater := ha.NewCloudflareDNSUpdater(cfg.HA.Cloudflare, nil)
	var dns ha.DNSUpdater
	if cfUpdater.Configured() {
		dns = cfUpdater
	}
	feishu := notifier.NewFeishuNotifier(cfg.Notify)
	stateRepo := ha.NewJSONStateRepo(cfg.HA.StateFile)

	deps := ha.ArbiterDeps{
		Prober:   prober,
		Fencer:   fencer,
		Restorer: restorer,
		Services: services,
		DNS:      dns,
		Notifier: feishu,
		State:    stateRepo,
	}
	return deps, prober, fencer, services, dns, feishu, stateRepo
}

func runHAArbiter(args []string) {
	fs := flag.NewFlagSet("ha-arbiter", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	deps, _, _, _, _, _, _ := buildHADeps(cfg)
	arb := ha.NewArbiter(cfg, deps)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := arb.Run(ctx); err != nil {
		log.Fatalf("ha-arbiter failed: %v", err)
	}
}

func runHAFailback(args []string) {
	fs := flag.NewFlagSet("ha-failback", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	dryRun := fs.Bool("dry-run", false, "verify connectivity and standby DB integrity without cutting over")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	_, prober, fencer, services, dns, feishu, stateRepo := buildHADeps(cfg)
	coord := ha.NewFailbackCoordinator(cfg, prober, fencer, services, dns, feishu, stateRepo)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := coord.Execute(ctx, *dryRun); err != nil {
		log.Fatalf("ha-failback failed: %v", err)
	}
	st, err := stateRepo.Load()
	mustJSON(map[string]any{"ok": true, "dry_run": *dryRun, "state": st}, err)
}

func runHAStatus(args []string) {
	fs := flag.NewFlagSet("ha-status", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	_, prober, _, _, _, _, stateRepo := buildHADeps(cfg)
	st, err := stateRepo.Load()
	if err != nil {
		log.Fatalf("load ha state failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out := map[string]any{
		"role":  cfg.NormalizedRole(),
		"node":  cfg.EffectiveNodeID(),
		"state": st,
	}
	if strings.TrimSpace(cfg.HA.PrimaryPublicURL) != "" {
		out["live_public_probe"] = prober.Probe(ctx, cfg.HA.PrimaryPublicURL)
	}
	if strings.TrimSpace(cfg.HA.PrimaryWGURL) != "" {
		out["live_wg_probe"] = prober.Probe(ctx, cfg.HA.PrimaryWGURL)
	}
	mustJSON(out, nil)
}

func runHASync(args []string) {
	fs := flag.NewFlagSet("ha-sync", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	remoteHost := fs.String("remote-host", "", "override standby ssh host")
	remoteUser := fs.String("remote-user", "", "override standby ssh user")
	remotePort := fs.Int("remote-port", 0, "override standby ssh port")
	remoteBin := fs.String("remote-bin", "", "override remote intel-hub binary path")
	remoteOut := fs.String("remote-out", "", "override remote target snapshot path")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	if v := strings.TrimSpace(*remoteHost); v != "" {
		cfg.HA.SyncRemoteHost = v
	}
	if v := strings.TrimSpace(*remoteUser); v != "" {
		cfg.HA.SyncRemoteUser = v
	}
	if *remotePort > 0 {
		cfg.HA.SyncRemotePort = *remotePort
	}
	if v := strings.TrimSpace(*remoteBin); v != "" {
		cfg.HA.SyncRemoteBin = v
	}
	if v := strings.TrimSpace(*remoteOut); v != "" {
		cfg.HA.SyncRemoteOut = v
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	stats, err := ha.SyncSnapshotOverSSH(ctx, cfg.HA, cfg.Server.DBPath)
	mustJSON(stats, err)
}

func runHASyncRecv(args []string) {
	// Stdout carries the binary delta protocol; keep logs strictly on stderr.
	log.SetOutput(os.Stderr)
	fs := flag.NewFlagSet("ha-sync-recv", flag.ExitOnError)
	outPath := fs.String("out", "~/backups/intel-hub/intel_hub_live.db", "target snapshot db path")
	_ = fs.Parse(args)

	dest := config.ExpandPath(strings.TrimSpace(*outPath))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	stats, err := ha.ReceiveDeltaStream(ctx, dest, os.Stdin, os.Stdout)
	if err != nil {
		log.Fatalf("ha-sync-recv failed: %v", err)
	}
	log.Printf("[ha-sync-recv] updated %s (%d/%d chunks changed, %d bytes, %dms)",
		dest, stats.ChangedChunks, stats.TotalChunks, stats.TotalBytes, stats.ElapsedMS)
}

func runSyncCapital(args []string) {
	fs := flag.NewFlagSet("sync-capital", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	market := fs.String("market", "cn", "market to sync: cn|hk|us|all")
	_ = fs.Parse(args)

	cfg, st := loadConfigAndStore(*cfgPath)
	defer st.Close()

	capRepo := capital.NewRepo(st)
	if err := capRepo.Migrate(); err != nil {
		log.Fatalf("capital migrate failed: %v", err)
	}
	engine := capital.NewEngine(capRepo, cfg.Server.TushareToken, cfg.Server.SECUserAgent)
	feishu := notifier.NewFeishuNotifier(cfg.Notify)
	fcm, _ := notifier.NewFCMNotifier(cfg.Notify.FCMServiceAccountPath, cfg.Notify.FCMProjectID)
	srv := api.NewServer(cfg, st, api.NewHub(), scorer.NewClient(cfg.LLM), pipeline.NewEnricher(cfg.Search, st), feishu, fcm)
	engine.SetAlertSink(func(ctx context.Context, ev *model.IntelEvent) {
		if saved, err := st.InsertEvent(ctx, ev); err == nil && saved != nil {
			srv.OnEventCreated(ctx, saved)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	if err := engine.TriggerSync(ctx, *market); err != nil {
		log.Fatalf("sync-capital(%s) failed: %v", *market, err)
	}
	statuses, err := capRepo.ListSyncStatuses(ctx)
	mustJSON(statuses, err)
}

func runBackfillEmbeddings(args []string) {
	fs := flag.NewFlagSet("backfill-embeddings", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	days := fs.Int("days", 3, "lookback days to backfill")
	limit := fs.Int("limit", 500, "maximum events to backfill")
	batchSize := fs.Int("batch", 16, "embedding batch size")
	_ = fs.Parse(args)

	cfg, st := loadConfigAndStore(*cfgPath)
	defer st.Close()

	emb := scorer.NewEmbeddingClient(cfg.Filters.SemanticDedup)
	if !emb.Enabled() {
		log.Fatal("embedding client is disabled or missing API key (check OPENCODE_GO_API_KEY / INTEL_EMBEDDING_API_KEY)")
	}
	emb.SetUsageHook(func(rec model.LLMUsageRecord) {
		_ = st.RecordLLMUsage(context.Background(), rec)
	})

	ctx := context.Background()
	sinceTS := time.Now().Add(-time.Duration(*days) * 24 * time.Hour).Unix()
	missing, err := st.ListEventsMissingEmbeddings(ctx, sinceTS, emb.Model(), emb.Dims(), *limit)
	if err != nil {
		log.Fatalf("list missing embeddings: %v", err)
	}
	if *batchSize <= 0 {
		*batchSize = 16
	}
	embedded := 0
	failed := 0
	for start := 0; start < len(missing); start += *batchSize {
		end := start + *batchSize
		if end > len(missing) {
			end = len(missing)
		}
		chunk := missing[start:end]
		texts := make([]string, len(chunk))
		for i, ev := range chunk {
			texts[i] = pipeline.BuildCanonicalEmbeddingText(ev.Category, ev.ZhTitle, ev.ImpactAnalysis, ev.Entities)
		}
		vecs, _, err := emb.EmbedBatch(ctx, texts)
		if err != nil {
			log.Printf("[backfill] batch %d..%d failed: %v", start, end, err)
			failed += len(chunk)
		} else {
			for i, ev := range chunk {
				if err := st.UpsertEventEmbedding(ctx, ev.ID, emb.Model(), emb.Dims(), scorer.EncodeFloat32LE(vecs[i]), ev.CreatedAt); err != nil {
					log.Printf("[backfill] save event=%d failed: %v", ev.ID, err)
					failed++
					continue
				}
				embedded++
			}
		}
		if end < len(missing) {
			time.Sleep(300 * time.Millisecond)
		}
	}

	mustJSON(map[string]any{
		"model":         emb.Model(),
		"dims":          emb.Dims(),
		"total_missing": len(missing),
		"embedded":      embedded,
		"failed":        failed,
	}, nil)
}

func runDedupEval(args []string) {
	fs := flag.NewFlagSet("dedup-eval", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config path")
	dbPath := fs.String("db", "", "override sqlite db path (read-only)")
	days := fs.Int("days", 7, "lookback days")
	limit := fs.Int("limit", 400, "maximum events to evaluate")
	highTh := fs.Float64("high", 0, "override high_sim_threshold")
	grayTh := fs.Float64("gray", 0, "override gray_sim_threshold")
	runJudge := fs.Bool("judge", false, "also invoke LLM judge on gray-zone samples (max 25)")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath, "~/.hermes/.env", "~/.hermes/intel/.env")
	if err != nil {
		log.Fatalf("load config failed: %v", err)
	}
	if *highTh > 0 {
		cfg.Filters.SemanticDedup.HighSimThreshold = *highTh
	}
	if *grayTh > 0 {
		cfg.Filters.SemanticDedup.GraySimThreshold = *grayTh
	}
	targetDB := cfg.Server.DBPath
	if strings.TrimSpace(*dbPath) != "" {
		targetDB = config.ExpandPath(strings.TrimSpace(*dbPath))
	}
	st, err := store.OpenReadOnly(targetDB)
	if err != nil {
		log.Fatalf("open readonly db (%s): %v", targetDB, err)
	}
	defer st.Close()

	ctx := context.Background()
	events, err := st.ListRecentEventsForDedup(ctx, time.Duration(*days)*24*time.Hour, *limit)
	if err != nil {
		log.Fatalf("list events: %v", err)
	}
	// Replay chronologically (oldest -> newest)
	sort.Slice(events, func(i, j int) bool {
		if events[i].CreatedAt != events[j].CreatedAt {
			return events[i].CreatedAt < events[j].CreatedAt
		}
		return events[i].ID < events[j].ID
	})

	sdCfg := cfg.Filters.SemanticDedup
	emb := scorer.NewEmbeddingClient(sdCfg)
	llm := scorer.NewClient(cfg.LLM)

	vecByID := make(map[int64][]float32, len(events))
	if rows, rerr := st.ListRecentEmbeddings(ctx, time.Duration(*days+1)*24*time.Hour, len(events)+100, emb.Model(), emb.Dims()); rerr == nil {
		for _, row := range rows {
			if vec := scorer.DecodeFloat32LE(row.Vector); len(vec) == row.Dims {
				vecByID[row.EventID] = vec
			}
		}
	}

	// Compute missing vectors in-memory only (read-only dry run)
	var needEmbed []model.IntelEvent
	if emb.Enabled() {
		for _, ev := range events {
			if _, ok := vecByID[ev.ID]; !ok {
				needEmbed = append(needEmbed, ev)
			}
		}
		for start := 0; start < len(needEmbed); start += 16 {
			end := start + 16
			if end > len(needEmbed) {
				end = len(needEmbed)
			}
			chunk := needEmbed[start:end]
			texts := make([]string, len(chunk))
			for i, ev := range chunk {
				texts[i] = pipeline.BuildCanonicalEmbeddingText(ev.Category, ev.ZhTitle, ev.ImpactAnalysis, ev.Entities)
			}
			vecs, _, berr := emb.EmbedBatch(ctx, texts)
			if berr != nil {
				log.Printf("[dedup-eval] embed batch %d..%d warning: %v", start, end, berr)
				continue
			}
			for i, ev := range chunk {
				vecByID[ev.ID] = vecs[i]
			}
			if end < len(needEmbed) {
				time.Sleep(250 * time.Millisecond)
			}
		}
	}

	type evalPair struct {
		NewCode        string  `json:"new_code"`
		NewTitle       string  `json:"new_title"`
		NewSource      string  `json:"new_source"`
		MatchCode      string  `json:"match_code"`
		MatchTitle     string  `json:"match_title"`
		MatchSource    string  `json:"match_source"`
		CosineSim      float64 `json:"cosine_sim"`
		TitleSim       float64 `json:"title_sim"`
		SharedEntities int     `json:"shared_entities"`
		GuardDemoted   bool    `json:"guard_demoted,omitempty"`
		JudgeVerdict   string  `json:"judge_verdict,omitempty"`
		JudgeReason    string  `json:"judge_reason,omitempty"`
	}

	vc := pipeline.NewVectorCache(emb.Model(), emb.Dims(), len(events)+16)
	seenByID := make(map[int64]model.IntelEvent, len(events))
	windowSec := int64(sdCfg.WindowHours) * 3600
	if windowSec <= 0 {
		windowSec = 72 * 3600
	}

	hist := map[string]int{">=0.90": 0, "0.85-0.90": 0, "0.80-0.85": 0, "0.75-0.80": 0, "0.70-0.75": 0, "<0.70": 0}
	var directPairs []evalPair
	var grayPairs []evalPair
	guardDemotedCount := 0
	judgeCalls := 0
	judgeBreakdown := map[string]int{"DUPLICATE": 0, "UPDATE": 0, "NEW": 0}

	for _, ev := range events {
		vec := vecByID[ev.ID]
		scored := model.ScoreResult{
			Score:    ev.Score,
			Category: ev.Category,
			ZhTitle:  ev.ZhTitle,
			Impact:   ev.ImpactAnalysis,
			Entities: pipeline.CanonicalizeEntities(ev.Entities),
		}
		raw := model.RawItem{
			SourceName:  ev.SourceName,
			Title:       ev.RawTitle,
			PublishedAt: ev.PublishedAt,
		}

		cutoff := ev.CreatedAt - windowSec
		var cands []pipeline.DedupCandidate
		if len(vec) > 0 {
			hits := vc.SearchTopK(vec, cutoff, 5)
			if len(hits) > 0 {
				topSim := hits[0].Sim
				switch {
				case topSim >= 0.90:
					hist[">=0.90"]++
				case topSim >= 0.85:
					hist["0.85-0.90"]++
				case topSim >= 0.80:
					hist["0.80-0.85"]++
				case topSim >= 0.75:
					hist["0.75-0.80"]++
				case topSim >= 0.70:
					hist["0.70-0.75"]++
				default:
					hist["<0.70"]++
				}
			}
			for _, h := range hits {
				prev, ok := seenByID[h.EventID]
				if !ok {
					continue
				}
				cands = append(cands, pipeline.BuildEvalCandidate(prev, h.Sim, true, scored))
			}
		}

		action, directCand, grayCands := pipeline.ClassifyDedupCandidates(cands, scored, raw, sdCfg)
		switch action {
		case pipeline.ActionDirectDuplicate:
			if directCand != nil {
				directPairs = append(directPairs, evalPair{
					NewCode:        ev.EventCode,
					NewTitle:       ev.ZhTitle,
					NewSource:      ev.SourceName,
					MatchCode:      directCand.Event.EventCode,
					MatchTitle:     directCand.Event.ZhTitle,
					MatchSource:    directCand.Event.SourceName,
					CosineSim:      directCand.CosineSim,
					TitleSim:       directCand.TitleSim,
					SharedEntities: directCand.SharedEntities,
				})
			}
		case pipeline.ActionGrayZoneJudge:
			if len(grayCands) > 0 {
				top := grayCands[0]
				demoted := top.HasCosine && top.CosineSim >= sdCfg.HighSimThreshold
				if demoted {
					guardDemotedCount++
				}
				pair := evalPair{
					NewCode:        ev.EventCode,
					NewTitle:       ev.ZhTitle,
					NewSource:      ev.SourceName,
					MatchCode:      top.Event.EventCode,
					MatchTitle:     top.Event.ZhTitle,
					MatchSource:    top.Event.SourceName,
					CosineSim:      top.CosineSim,
					TitleSim:       top.TitleSim,
					SharedEntities: top.SharedEntities,
					GuardDemoted:   demoted,
				}
				if *runJudge && judgeCalls < 25 {
					judgeCalls++
					jCands := make([]scorer.DedupJudgeCandidate, 0, len(grayCands))
					for _, gc := range grayCands {
						jCands = append(jCands, scorer.DedupJudgeCandidate{
							EventCode:   gc.Event.EventCode,
							ZhTitle:     gc.Event.ZhTitle,
							Impact:      gc.Event.ImpactAnalysis,
							SourceName:  gc.Event.SourceName,
							PublishedAt: gc.Event.PublishedAt,
							CosineSim:   gc.CosineSim,
							HasCosine:   gc.HasCosine,
						})
					}
					if jRes, _, jerr := llm.JudgeDuplicate(ctx, scored, raw, jCands); jerr == nil {
						pair.JudgeVerdict = jRes.Verdict
						pair.JudgeReason = jRes.Reason
						judgeBreakdown[jRes.Verdict]++
					}
				}
				grayPairs = append(grayPairs, pair)
			}
		}

		// Add accepted unique stories into replay index
		if action != pipeline.ActionDirectDuplicate {
			seenByID[ev.ID] = ev
			if len(vec) > 0 {
				vc.Add(ev.ID, ev.CreatedAt, vec)
			}
		}
	}

	totalDirect := len(directPairs)
	totalGray := len(grayPairs)
	if len(directPairs) > 25 {
		directPairs = directPairs[:25]
	}
	if len(grayPairs) > 25 {
		grayPairs = grayPairs[:25]
	}

	mustJSON(map[string]any{
		"db":                   targetDB,
		"model":                emb.Model(),
		"dims":                 emb.Dims(),
		"high_sim_threshold":   sdCfg.HighSimThreshold,
		"gray_sim_threshold":   sdCfg.GraySimThreshold,
		"events_evaluated":     len(events),
		"vectors_available":    len(vecByID),
		"cosine_histogram":     hist,
		"direct_duplicates":    totalDirect,
		"gray_zone_count":      totalGray,
		"safety_guard_demoted": guardDemotedCount,
		"judge_breakdown":      judgeBreakdown,
		"direct_samples":       directPairs,
		"gray_samples":         grayPairs,
	}, nil)
}

func collectQuantWatchlistSymbols(ctx context.Context, st *store.Store, capRepo *capital.Repo) []string {
	var raw []string
	if st != nil {
		if items, err := st.ListStockWatchlist(ctx); err == nil {
			for _, it := range items {
				m, sym := model.NormalizeStockSymbol(it.Market, it.Symbol)
				if sym == "" {
					continue
				}
				prefix := strings.ToUpper(m)
				if prefix != "CN" && prefix != "HK" && prefix != "US" && prefix != "CRYPTO" {
					continue
				}
				if canon, _, _, nerr := market.NormalizeSymbol(prefix + ":" + sym); nerr == nil {
					raw = append(raw, canon)
				}
			}
		}
	}
	if capRepo != nil {
		if items, err := capRepo.ListWatchlist(ctx, ""); err == nil {
			for _, w := range items {
				var candidate string
				switch strings.ToLower(strings.TrimSpace(w.Market)) {
				case "cn_etf":
					candidate = "CN:" + w.Code
				case "hk_stock":
					candidate = "HK:" + w.Code
				case "crypto":
					candidate = "CRYPTO:" + w.Code
				default:
					continue
				}
				if canon, _, _, nerr := market.NormalizeSymbol(candidate); nerr == nil {
					raw = append(raw, canon)
				}
			}
		}
	}
	return raw
}

func mustJSON(v any, err error) {
	if err != nil {
		log.Fatal(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
