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
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"intel-hub/internal/api"
	"intel-hub/internal/capital"
	"intel-hub/internal/collector"
	"intel-hub/internal/config"
	"intel-hub/internal/ha"
	"intel-hub/internal/model"
	"intel-hub/internal/notifier"
	"intel-hub/internal/pipeline"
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
  intel-hub test-push [--score 9]               生成一条测试突发事件，验证 WS/FCM/飞书通知`)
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
	feishu := notifier.NewFeishuNotifier(cfg.Notify)
	fcm, err := notifier.NewFCMNotifier(cfg.Notify.FCMServiceAccountPath, cfg.Notify.FCMProjectID)
	if err != nil {
		log.Printf("[fcm] disabled due to init error: %v", err)
	} else if fcm.Enabled() {
		log.Printf("[fcm] HTTP v1 high-priority push enabled (project=%s)", fcm.ProjectID())
	}

	srv := api.NewServer(cfg, st, hub, llm, enricher, feishu, fcm)
	if savedPolicy, err := st.GetSetting(context.Background(), "notification_policy"); err == nil && savedPolicy != "" {
		var p model.NotificationPolicy
		if err := json.Unmarshal([]byte(savedPolicy), &p); err == nil {
			srv.SetNotificationPolicy(p)
			log.Printf("[intel-hub] restored notification policy from SQLite: min_score=%d categories=%v feishu=%v daily_digest=%v",
				p.MinPushScore, p.Categories, p.EnableFeishu, p.EnableDailyDigest)
		}
	}
	engine := pipeline.NewEngine(cfg, st, llm, enricher, srv)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	capRepo := capital.NewRepo(st)
	var capEngine *capital.Engine
	if cfg.IsStandby() {
		log.Printf("[intel-hub] standby read-only mode enabled (collectors, migrations, and writes disabled; node=%s)", cfg.EffectiveNodeID())
		capEngine = capital.NewEngine(capRepo, "", "")
	} else {
		// Start collectors only on primary active node
		feedPoller := collector.NewFeedPoller(cfg.Feeds, st, engine.ProcessBatch)
		feedPoller.Start(ctx)

		twCollector := collector.NewTwitterAPICollector(cfg.TwitterAPI, cfg.Budget, st, engine.ProcessBatch)
		twCollector.Start(ctx)

		fhCollector := collector.NewFinnhubCollector(cfg.Finnhub, st, engine.ProcessBatch)
		fhCollector.Start(ctx)

		// Daily maintenance loop: 21:00 UTC+8 executive digest + 03:30 UTC+8 backup & fingerprint prune.
		go runMaintenanceLoop(ctx, cfg, st, srv)

		// Capital Flow Web Dashboard (dedicated 127.0.0.1:8788 listener sharing SQLite WAL & encrypted auth)
		if err := capRepo.Migrate(); err != nil {
			log.Fatalf("capital migrate failed: %v", err)
		}
		capEngine = capital.NewEngine(capRepo, cfg.Server.TushareToken, cfg.Server.SECUserAgent)
		capEngine.SetAlertSink(func(ctx context.Context, ev *model.IntelEvent) {
			saved, err := st.InsertEvent(ctx, ev)
			if err != nil || saved == nil {
				return
			}
			srv.OnEventCreated(ctx, saved)
		})
		capEngine.Start(ctx)
	}
	var capSrv *http.Server
	if strings.TrimSpace(cfg.Server.CapitalWebAddr) != "" {
		capWeb := capital.NewWebServer(cfg, st, capEngine)
		capSrv = &http.Server{
			Addr:              cfg.Server.CapitalWebAddr,
			Handler:           capWeb.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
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
	}

	go func() {
		log.Printf("[intel-hub] listening on http://%s (role=%s, node=%s, db=%s, feeds=%d, twitter=%v, finnhub=%v)",
			cfg.Server.ListenAddr, cfg.NormalizedRole(), cfg.EffectiveNodeID(), cfg.Server.DBPath, len(cfg.Feeds), cfg.TwitterAPI.Enabled, cfg.Finnhub.Enabled)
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

func mustJSON(v any, err error) {
	if err != nil {
		log.Fatal(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
