package ha

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

type stubProber struct {
	mu      sync.Mutex
	results map[string]model.ProbeSnapshot
}

func (s *stubProber) Probe(_ context.Context, url string) model.ProbeSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if snap, ok := s.results[url]; ok {
		return snap
	}
	return model.ProbeSnapshot{OK: false, Error: "unreachable"}
}

type stubFencer struct {
	res FenceResult
	err error
	cnt int
}

func (f *stubFencer) FencePrimary(context.Context) (FenceResult, error) {
	f.cnt++
	return f.res, f.err
}

type stubRestorer struct {
	res RestoreResult
	err error
	cnt int
}

func (r *stubRestorer) RestoreStandbyDB(context.Context) (RestoreResult, error) {
	r.cnt++
	return r.res, r.err
}

type stubServices struct {
	active  map[string]bool
	started []string
	stopped []string
	err     error
}

func (s *stubServices) Start(_ context.Context, unit string) error {
	if s.err != nil {
		return s.err
	}
	s.started = append(s.started, unit)
	if s.active != nil {
		s.active[unit] = true
	}
	return nil
}

func (s *stubServices) Stop(_ context.Context, unit string) error {
	s.stopped = append(s.stopped, unit)
	if s.active != nil {
		s.active[unit] = false
	}
	return nil
}

func (s *stubServices) Restart(ctx context.Context, unit string) error {
	return s.Start(ctx, unit)
}

func (s *stubServices) IsActive(_ context.Context, unit string) (bool, error) {
	return s.active[unit], nil
}

type stubDNS struct {
	switched []string
	err      error
}

func (d *stubDNS) SwitchCNAME(_ context.Context, target string) error {
	if d.err != nil {
		return d.err
	}
	d.switched = append(d.switched, target)
	return nil
}

type stubAlert struct {
	mu    sync.Mutex
	cards []struct{ level, title, body string }
}

func (a *stubAlert) SendHAAlertCard(_ context.Context, level, title, body string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cards = append(a.cards, struct{ level, title, body string }{level, title, body})
	return nil
}

func newTestHAConfig(dir string) *config.Config {
	cfg := config.DefaultConfig()
	cfg.HA.Enabled = true
	cfg.HA.Role = "standby"
	cfg.HA.NodeID = "standby-vps"
	cfg.HA.PrimaryPublicURL = "https://intel.example.com/api/v1/health"
	cfg.HA.PrimaryWGURL = "http://10.0.0.1:8789/internal/ha/health"
	cfg.HA.FailThreshold = 3
	cfg.HA.StandbyServiceName = "intel-hub.service"
	cfg.HA.StateFile = filepath.Join(dir, "ha_state.json")
	cfg.HA.Cloudflare.PrimaryTarget = "primary.cfargotunnel.com"
	cfg.HA.Cloudflare.StandbyTarget = "standby.cfargotunnel.com"
	return cfg
}

func TestArbiterDualPathPreventsFalseFailoverAndTriggersOn3Misses(t *testing.T) {
	dir := t.TempDir()
	cfg := newTestHAConfig(dir)

	prober := &stubProber{
		results: map[string]model.ProbeSnapshot{
			cfg.HA.PrimaryPublicURL: {OK: false, Error: "cf 502"},
			cfg.HA.PrimaryWGURL:     {OK: true, StatusCode: 200}, // wg0 still alive -> public jitter only
		},
	}
	fencer := &stubFencer{res: FenceResult{Reachable: false, Fenced: false, Detail: "timeout"}}
	restorer := &stubRestorer{res: RestoreResult{TargetDB: filepath.Join(dir, "intel_hub.db"), Source: "litestream"}}
	services := &stubServices{active: map[string]bool{}}
	dns := &stubDNS{}
	notifier := &stubAlert{}
	stateRepo := NewJSONStateRepo(cfg.HA.StateFile)

	arb := NewArbiter(cfg, ArbiterDeps{
		Prober:   prober,
		Fencer:   fencer,
		Restorer: restorer,
		Services: services,
		DNS:      dns,
		Notifier: notifier,
		State:    stateRepo,
	})

	ctx := context.Background()

	// Public fails while wg0 succeeds -> stays healthy.
	for i := 0; i < 4; i++ {
		if err := arb.Step(ctx); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	st, _ := stateRepo.Load()
	if st.Phase != model.PhaseHealthy || st.FailCount != 0 || restorer.cnt != 0 {
		t.Fatalf("wg0-alive should keep healthy without failover, got %+v", st)
	}

	// Now both paths fail twice -> degraded, not failed over yet.
	prober.mu.Lock()
	prober.results[cfg.HA.PrimaryWGURL] = model.ProbeSnapshot{OK: false, Error: "dial timeout"}
	prober.mu.Unlock()

	for i := 1; i <= 2; i++ {
		if err := arb.Step(ctx); err != nil {
			t.Fatalf("fail step %d: %v", i, err)
		}
		st, _ = stateRepo.Load()
		if st.Phase != model.PhaseDegraded || st.FailCount != i || restorer.cnt != 0 {
			t.Fatalf("expected degraded count=%d, got %+v", i, st)
		}
	}

	// Single wg0 recovery resets streak back to 0.
	prober.mu.Lock()
	prober.results[cfg.HA.PrimaryWGURL] = model.ProbeSnapshot{OK: true}
	prober.mu.Unlock()
	if err := arb.Step(ctx); err != nil {
		t.Fatalf("recovery step: %v", err)
	}
	st, _ = stateRepo.Load()
	if st.FailCount != 0 || st.Phase != model.PhaseHealthy {
		t.Fatalf("expected streak reset on wg0 recovery, got %+v", st)
	}

	// Three consecutive dual-path failures trigger failover once.
	prober.mu.Lock()
	prober.results[cfg.HA.PrimaryWGURL] = model.ProbeSnapshot{OK: false, Error: "dial timeout"}
	prober.mu.Unlock()
	for i := 0; i < 3; i++ {
		if err := arb.Step(ctx); err != nil {
			t.Fatalf("trigger step %d: %v", i, err)
		}
	}

	st, _ = stateRepo.Load()
	if st.Phase != model.PhaseStandbyActive || st.ActiveNode != "standby" {
		t.Fatalf("expected standby_active, got %+v", st)
	}
	if fencer.cnt != 1 || restorer.cnt != 1 || len(services.started) != 1 || len(dns.switched) != 1 || dns.switched[0] != cfg.HA.Cloudflare.StandbyTarget {
		t.Fatalf("unexpected failover actions: fence=%d restore=%d started=%v dns=%v", fencer.cnt, restorer.cnt, services.started, dns.switched)
	}
	if len(notifier.cards) != 1 || notifier.cards[0].level != "critical" {
		t.Fatalf("expected 1 critical feishu alert, got %+v", notifier.cards)
	}

	// Subsequent ticks after activation (and even if primary returns) MUST NOT re-trigger failover or auto-failback.
	prober.mu.Lock()
	prober.results[cfg.HA.PrimaryPublicURL] = model.ProbeSnapshot{OK: true}
	prober.results[cfg.HA.PrimaryWGURL] = model.ProbeSnapshot{OK: true}
	prober.mu.Unlock()
	if err := arb.Step(ctx); err != nil {
		t.Fatalf("post-failover step: %v", err)
	}
	if restorer.cnt != 1 || len(dns.switched) != 1 {
		t.Fatalf("expected idempotent standby_active without duplicate actions")
	}
}

func TestArbiterAbortsWhenFencingFails(t *testing.T) {
	dir := t.TempDir()
	cfg := newTestHAConfig(dir)
	cfg.HA.FailThreshold = 1

	prober := &stubProber{results: map[string]model.ProbeSnapshot{}}
	fencer := &stubFencer{res: FenceResult{Reachable: true, Fenced: false}, err: errors.New("still active")}
	restorer := &stubRestorer{}
	dns := &stubDNS{}
	notifier := &stubAlert{}
	stateRepo := NewJSONStateRepo(cfg.HA.StateFile)

	arb := NewArbiter(cfg, ArbiterDeps{
		Prober:   prober,
		Fencer:   fencer,
		Restorer: restorer,
		Services: &stubServices{active: map[string]bool{}},
		DNS:      dns,
		Notifier: notifier,
		State:    stateRepo,
	})

	err := arb.Step(context.Background())
	if err == nil {
		t.Fatalf("expected error when fencing fails")
	}
	if restorer.cnt != 0 || len(dns.switched) != 0 {
		t.Fatalf("must not restore or switch DNS when fencing fails")
	}
	st, _ := stateRepo.Load()
	if st.Phase != model.PhaseError {
		t.Fatalf("expected error phase, got %s", st.Phase)
	}
}

func TestCloudflareDNSUpdaterSwitchCNAME(t *testing.T) {
	var putBodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/dns_records"):
			name := r.URL.Query().Get("name")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{{
					"id":      "rec_" + name,
					"type":    "CNAME",
					"name":    name,
					"content": "old.cfargotunnel.com",
					"proxied": true,
					"ttl":     1,
				}},
			})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/dns_records/"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			putBodies = append(putBodies, body)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": body})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	proxied := true
	updater := NewCloudflareDNSUpdater(config.CloudflareDNSConfig{
		APIToken:    "tok-test",
		ZoneID:      "zone-123",
		RecordNames: []string{"intel.example.com", "board.example.com"},
		Proxied:     &proxied,
		TTL:         1,
	}, srv.Client())
	updater.baseURL = srv.URL

	if err := updater.SwitchCNAME(context.Background(), "new.cfargotunnel.com"); err != nil {
		t.Fatalf("SwitchCNAME failed: %v", err)
	}
	if len(putBodies) != 2 {
		t.Fatalf("expected 2 PUT calls, got %d", len(putBodies))
	}
	if putBodies[0]["content"] != "new.cfargotunnel.com" || putBodies[0]["proxied"] != true {
		t.Fatalf("unexpected PUT payload: %+v", putBodies[0])
	}
}

func TestLitestreamRestorerFallbackToValidBackupSnapshot(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create valid older snapshot + corrupted newer file; restorer should skip corrupt file and pick valid snapshot.
	validDB := filepath.Join(backupDir, "intel_hub_valid.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(validDB))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE intel_events (id INTEGER PRIMARY KEY); INSERT INTO intel_events(id) VALUES (42);`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	corruptDB := filepath.Join(backupDir, "intel_hub_newer_corrupt.db")
	if err := os.WriteFile(corruptDB, []byte("not-a-sqlite-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(corruptDB, future, future)

	targetDB := filepath.Join(dir, "live", "intel_hub.db")
	restorer := NewLitestreamRestorer("nonexistent-litestream-bin", filepath.Join(dir, "replica"), targetDB, backupDir)
	res, err := restorer.RestoreStandbyDB(context.Background())
	if err != nil {
		t.Fatalf("RestoreStandbyDB fallback failed: %v", err)
	}
	if res.Source != validDB {
		t.Fatalf("expected valid backup fallback %q, got %q", validDB, res.Source)
	}
	if err := VerifySQLiteIntegrity(context.Background(), targetDB); err != nil {
		t.Fatalf("restored DB integrity check failed: %v", err)
	}
}

func TestWithStandbyReadOnlyMiddleware(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.HA.NodeID = "standby-vps"
	cfg.HA.Role = "standby"

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	h := WithStandbyReadOnlyMiddleware(cfg, true, inner)

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || getRec.Header().Get("X-IntelHub-Node") != "standby-vps" {
		t.Fatalf("GET on standby failed: code=%d node=%q", getRec.Code, getRec.Header().Get("X-IntelHub-Node"))
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/settings", strings.NewReader("{}"))
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on standby POST, got %d", postRec.Code)
	}
}
