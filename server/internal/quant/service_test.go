package quant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"intel-hub/internal/capital"
	"intel-hub/internal/store"
)

func TestQuantRiskPolicyKillSwitchAndSignals(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "quant.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	capRepo := capital.NewRepo(st)
	if err := capRepo.Migrate(); err != nil {
		t.Fatalf("migrate capital: %v", err)
	}
	ctx := context.Background()
	_ = capRepo.UpsertCryptoSnapshot(ctx, capital.CryptoMarketSnapshot{
		Symbol:           "BTC",
		Name:             "Bitcoin",
		SpotPriceUSD:     45300,
		TotalOIUSD:       3500000000,
		OKXFundingAnnual: 12.0,
		OKXTakerNetUSD:   28000000,
	})
	_ = capRepo.UpsertCryptoSnapshot(ctx, capital.CryptoMarketSnapshot{
		Symbol:           "SOL",
		Name:             "Solana",
		SpotPriceUSD:     58.5,
		TotalOIUSD:       450000000,
		OKXFundingAnnual: -18.5,
		OKXTakerNetUSD:   1200000,
	})

	// Mock Freqtrade REST API sidecar
	var mu sync.Mutex
	var calls []string
	var gotAuth bool
	ftSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		mu.Lock()
		if ok && u == "ftuser" && p == "ftpass" {
			gotAuth = true
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/show_config":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"state":           "running",
				"strategy":        "MultiTimeframeTrendBreakout",
				"timeframe":       "1h",
				"dry_run":         true,
				"max_open_trades": 3,
				"stake_amount":    300.0,
				"stake_currency":  "USDT",
				"exchange":        "okx",
			})
		case "/api/v1/status":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"trade_id":     7,
					"pair":         "BTC/USDT:USDT",
					"is_short":     false,
					"open_rate":    45000.0,
					"current_rate": 45300.0,
					"stake_amount": 300.0,
					"profit_ratio": 0.0066,
					"profit_abs":   1.98,
					"open_date":    "2026-12-17 22:00:00",
				},
			})
		case "/api/v1/profit":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"profit_closed_coin":         124.5,
				"profit_closed_percent_mean": 1.85,
				"trade_count":                10,
				"winning_trades":             7,
				"losing_trades":              3,
				"winrate":                    0.7,
				"best_pair":                  "BTC/USDT:USDT",
				"max_drawdown":               0.032,
			})
		case "/api/v1/balance":
			_ = json.NewEncoder(w).Encode(map[string]any{"total": 10124.5})
		case "/api/v1/whitelist":
			_ = json.NewEncoder(w).Encode(map[string]any{"whitelist": []string{"BTC/USDT:USDT", "ETH/USDT:USDT"}})
		case "/api/v1/trades":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"trades": []map[string]any{
					{
						"trade_id":     3,
						"pair":         "ETH/USDT:USDT",
						"is_short":     false,
						"is_open":      false,
						"open_rate":    1400.0,
						"close_rate":   1445.0,
						"stake_amount": 300.0,
						"profit_ratio": 0.032,
						"profit_abs":   9.6,
						"open_date":    "2026-12-17 10:00:00",
						"close_date":   "2026-12-17 14:00:00",
						"exit_reason":  "trailing_stop_loss",
					},
				},
			})
		case "/api/v1/logs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"logs": [][]any{
					{"2026-12-17 15:44:27", float64(1797522267883), "freqtrade.worker", "INFO", "Bot heartbeat. PID=1, state='RUNNING'"},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
		}
	}))
	defer ftSrv.Close()

	svc := NewService(st, capRepo)
	svc.ConfigureSidecar(ftSrv.URL, "ftuser", "ftpass")

	ov := svc.Overview(ctx)
	mu.Lock()
	authOK := gotAuth
	mu.Unlock()
	if !ov.SidecarConnected || !authOK || ov.SidecarState != "running" {
		t.Fatalf("expected connected sidecar with basic auth, got %+v auth=%v", ov, authOK)
	}
	if len(ov.OpenTrades) != 1 || ov.OpenTrades[0].Pair != "BTC/USDT:USDT" || ov.Profit.WinRatePct != 70.0 {
		t.Fatalf("unexpected trades/profit: trades=%+v profit=%+v", ov.OpenTrades, ov.Profit)
	}
	if ov.StrategyRunning != "MultiTimeframeTrendBreakout" || ov.Timeframe != "1h" || ov.LastHeartbeat == "" {
		t.Fatalf("expected strategy/timeframe/heartbeat populated, got %+v", ov)
	}
	if len(ov.Whitelist) != 2 || len(ov.RecentTrades) != 1 || len(ov.RecentLogs) != 1 {
		t.Fatalf("expected whitelist/recentTrades/recentLogs, got wl=%d rt=%d rl=%d", len(ov.Whitelist), len(ov.RecentTrades), len(ov.RecentLogs))
	}
	if len(ov.Signals) != 2 {
		t.Fatalf("expected 2 live signal candidates (BTC long_bias + SOL short_squeeze_watch), got %+v", ov.Signals)
	}

	// Verify policy validation & persistence
	saved, err := svc.SavePolicy(ctx, RiskPolicy{
		DryRunOnly:      true,
		MaxOpenTrades:   999, // clamped/defaulted
		MaxStakeUSD:     400,
		MaxDailyLossPct: 2.5,
		MaxDrawdownPct:  8.0,
		ActiveStrategy:  "IntelHubFirsthandSignal",
		Exchange:        "okx",
	})
	if err != nil || saved.MaxOpenTrades != 3 || saved.MaxStakeUSD != 400 || saved.ActiveStrategy != "IntelHubFirsthandSignal" {
		t.Fatalf("unexpected saved policy: %+v err=%v", saved, err)
	}

	// Engage Kill-Switch -> must call stopbuy + forceexit + stop and block subsequent start
	ksPol, err := svc.SetKillSwitch(ctx, true)
	if err != nil || !ksPol.KillSwitchActive {
		t.Fatalf("SetKillSwitch failed: %v pol=%+v", err, ksPol)
	}
	if err := svc.Control(ctx, "start"); err == nil || !strings.Contains(err.Error(), "Kill-Switch") {
		t.Fatalf("expected start blocked while Kill-Switch active, got %v", err)
	}

	mu.Lock()
	joined := strings.Join(calls, ",")
	mu.Unlock()
	for _, want := range []string{"POST /api/v1/stopbuy", "POST /api/v1/forceexit", "POST /api/v1/stop"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected Kill-Switch to invoke %s, calls=%v", want, joined)
		}
	}

	// Release Kill-Switch -> start succeeds
	if _, err := svc.SetKillSwitch(ctx, false); err != nil {
		t.Fatalf("release kill switch failed: %v", err)
	}
	if err := svc.Control(ctx, "start"); err != nil {
		t.Fatalf("expected start after kill-switch release, got %v", err)
	}
}

func TestQuantControlBlocksStartWhenDryRunMismatches(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "quant_dryrun.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	var startCalled bool
	ftSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/show_config":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"state":    "stopped",
				"strategy": "MultiTimeframeTrendBreakout",
				"dry_run":  false,
			})
		case "/api/v1/start":
			startCalled = true
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
		}
	}))
	defer ftSrv.Close()

	svc := NewService(st, nil)
	svc.ConfigureSidecar(ftSrv.URL, "", "")
	ctx := context.Background()
	_, _ = svc.SavePolicy(ctx, RiskPolicy{DryRunOnly: true, ActiveStrategy: "MultiTimeframeTrendBreakout", Exchange: "okx"})

	if err := svc.Control(ctx, "start"); err == nil || !strings.Contains(err.Error(), "dry_run=false") {
		t.Fatalf("expected hard block when sidecar is live mode, got err=%v", err)
	}
	if startCalled {
		t.Fatalf("expected /api/v1/start NOT to be called on dry_run mismatch")
	}
}

func TestQuantOverviewDetectsPolicyMismatches(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "quant_mismatch.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ftSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/show_config":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"state":           "running",
				"strategy":        "OtherStrategy",
				"timeframe":       "15m",
				"dry_run":         false,
				"max_open_trades": 6,
				"stake_amount":    "unlimited",
				"exchange":        "binance",
			})
		case "/api/v1/status":
			_ = json.NewEncoder(w).Encode([]any{})
		case "/api/v1/trades":
			_ = json.NewEncoder(w).Encode(map[string]any{"trades": []any{}})
		case "/api/v1/logs":
			_ = json.NewEncoder(w).Encode(map[string]any{"logs": [][]any{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer ftSrv.Close()

	svc := NewService(st, nil)
	svc.ConfigureSidecar(ftSrv.URL, "", "")
	ctx := context.Background()
	_, _ = svc.SavePolicy(ctx, RiskPolicy{
		DryRunOnly:     true,
		MaxOpenTrades:  3,
		MaxStakeUSD:    500,
		ActiveStrategy: "MultiTimeframeTrendBreakout",
		Exchange:       "okx",
	})

	ov := svc.Overview(ctx)
	if ov.SidecarConfig == nil || ov.SidecarConfig.DryRun || ov.SidecarConfig.StakeRaw != "unlimited" {
		t.Fatalf("unexpected sidecar_config: %+v", ov.SidecarConfig)
	}
	if len(ov.PolicyMismatches) != 5 {
		t.Fatalf("expected 5 policy mismatches (dry_run, strategy, exchange, max_open_trades, stake), got %d: %v",
			len(ov.PolicyMismatches), ov.PolicyMismatches)
	}
}

func TestFetchSidecarConfigHandlesFloatUnlimitedAndNullMaxOpenTrades(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		rawVal   string
		wantMax  int
		wantDiff bool
	}{
		{"float_3_0", "3.0", 3, false},
		{"neg_one", "-1", -1, true},
		{"unlimited_str", `"unlimited"`, -1, true},
		{"null", "null", 0, false},
		{"nan_str", `"NaN"`, 0, false},
		{"neginf_str", `"-inf"`, 0, false},
		{"huge_float", `1e20`, -1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"state":"running","strategy":"TestStrat","timeframe":"1h","dry_run":true,"max_open_trades":` + tc.rawVal + `,"stake_amount":300,"exchange":"okx"}`))
			}))
			defer srv.Close()

			svc := NewService(nil, nil)
			svc.ConfigureSidecar(srv.URL, "", "")
			live, err := svc.fetchSidecarConfig(ctx)
			if err != nil {
				t.Fatalf("fetchSidecarConfig(%s) unexpected error: %v", tc.rawVal, err)
			}
			if live.MaxOpenTrades != tc.wantMax {
				t.Fatalf("got MaxOpenTrades=%d, want %d", live.MaxOpenTrades, tc.wantMax)
			}
			mismatches := computePolicyMismatches(RiskPolicy{
				DryRunOnly:     true,
				MaxOpenTrades:  3,
				MaxStakeUSD:    500,
				ActiveStrategy: "TestStrat",
				Exchange:       "okx",
			}, live)
			hasMaxDiff := len(mismatches) > 0
			if hasMaxDiff != tc.wantDiff {
				t.Fatalf("mismatch=%v (want %v): %v", hasMaxDiff, tc.wantDiff, mismatches)
			}
		})
	}
}
