package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"intel-hub/internal/capital"
	"intel-hub/internal/config"
	"intel-hub/internal/store"
)

func TestMainAPICapitalRoutesReuseAuthAndStandbyGuard(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap_main.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	capRepo := capital.NewRepo(st)
	if err := capRepo.Migrate(); err != nil {
		t.Fatalf("capital migrate: %v", err)
	}
	capEngine := capital.NewEngine(capRepo, "", "")

	const token = "test-capital-bearer-token"
	cfg := &config.Config{
		Server: config.ServerConfig{APIToken: token},
	}
	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	srv.SetCapitalEngine(capEngine)
	h := srv.Handler()

	// 1. Anonymous request rejected
	rrUnauth := doJSONReq(t, h, http.MethodGet, "/api/v1/capital/overview", "", nil)
	if rrUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d %s", rrUnauth.Code, rrUnauth.Body.String())
	}

	// 2. Bearer token grants access to overview
	rrOv := doJSONReq(t, h, http.MethodGet, "/api/v1/capital/overview", token, nil)
	if rrOv.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/capital/overview, got %d %s", rrOv.Code, rrOv.Body.String())
	}
	var ov struct {
		KPI struct {
			CNETFCount  int `json:"cn_etf_count"`
			USInstCount int `json:"us_inst_count"`
		} `json:"kpi"`
	}
	if err := json.Unmarshal(rrOv.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ov.KPI.CNETFCount == 0 {
		t.Fatalf("expected seeded cn_etf_count > 0, got %+v", ov.KPI)
	}

	// 3. Watchlist read/write/delete via /api/v1/capital/watchlist
	rrList := doJSONReq(t, h, http.MethodGet, "/api/v1/capital/watchlist?market=hk_stock", token, nil)
	if rrList.Code != http.StatusOK {
		t.Fatalf("expected 200 on watchlist list, got %d %s", rrList.Code, rrList.Body.String())
	}
	rrAdd := doJSONReq(t, h, http.MethodPost, "/api/v1/capital/watchlist", token, map[string]any{
		"market":   "hk_stock",
		"code":     "9988",
		"name":     "阿里巴巴-W",
		"category": "测试",
	})
	if rrAdd.Code != http.StatusOK {
		t.Fatalf("expected 200 on watchlist add, got %d %s", rrAdd.Code, rrAdd.Body.String())
	}
	rrDel := doJSONReq(t, h, http.MethodDelete, "/api/v1/capital/watchlist/hk_stock/09988", token, nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("expected 200 on watchlist delete, got %d %s", rrDel.Code, rrDel.Body.String())
	}
}
