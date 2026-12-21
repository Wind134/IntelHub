package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/diag"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/quant"
	"intel-hub/internal/store"
)

func TestHandleQuantProposeIntent_PaperAutoExecAndDiagAPI(t *testing.T) {
	dir := t.TempDir()
	diag.InitDefault(filepath.Join(dir, "logs"))
	defer diag.Default().Close()

	st, err := store.Open(filepath.Join(dir, "api_r5.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := &config.Config{
		Server: config.ServerConfig{APIToken: "test-token"},
	}
	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	cal := market.NewCalendar()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatal(err)
	}
	fg := market.NewFreshnessGuard(cal)
	bs := market.NewBarStore(64, cal)
	now := time.Now().UTC()
	if err := bs.IngestBar(market.Bar{
		Symbol:      "CRYPTO:SOL/USDT",
		CloseTimeMS: now.UnixMilli(),
		Open:        100,
		High:        101,
		Low:         99,
		Close:       100,
		Volume:      50,
	}); err != nil {
		t.Fatal(err)
	}
	fg.RecordTick(market.MarketCrypto, "CRYPTO:SOL/USDT", now)
	gw := quant.NewGateway(srv.QuantService(), led, fg, bs, cal)
	srv.SetQuantGateway(gw)

	handler := srv.Handler()

	// 1. Paper propose should auto-execute to FILLED when PaperAutoExecute is enabled (default).
	propBody, _ := json.Marshal(quant.ProposeRequest{
		AccountID:       "okx_paper",
		Symbol:          "CRYPTO:SOL/USDT",
		Side:            "BUY",
		RefPrice:        100,
		StopLoss:        95,
		Rationale:       "round5 manual propose test",
		AllowOfflineSim: true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/quant/intents/propose", bytes.NewReader(propBody))
	req.Header.Set("Authorization", "Bearer test-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for paper auto-exec propose, got %d: %s", rec.Code, rec.Body.String())
	}
	var filled ledger.OrderIntent
	if err := json.Unmarshal(rec.Body.Bytes(), &filled); err != nil {
		t.Fatal(err)
	}
	if filled.Status != "FILLED" {
		t.Fatalf("expected FILLED intent on paper auto-exec, got %s", filled.Status)
	}

	// 2. REAL account must stay PENDING even when PaperAutoExecute is true (and DryRunOnly is lifted).
	pol := gw.LoadPolicy(context.Background())
	pol.DryRunOnly = false
	pol.RealRequireApproval = true
	pol.PaperAutoExecute = true
	if _, err := srv.QuantService().SavePolicy(context.Background(), pol); err != nil {
		t.Fatal(err)
	}
	if _, err := st.WriteDB().ExecContext(context.Background(),
		`INSERT INTO q_accounts(account_id, broker, trd_env, base_currency, equity, cash, reconcile_frozen, frozen_reason, last_reconciled_at, updated_at)
		 VALUES('real_test', 'shadow', 'REAL', 'USDT', 10000, 10000, 0, '', 0, ?)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	realBody, _ := json.Marshal(quant.ProposeRequest{
		AccountID:       "real_test",
		Symbol:          "CRYPTO:SOL/USDT",
		Side:            "BUY",
		RefPrice:        100,
		StopLoss:        95,
		Rationale:       "real manual propose",
		AllowOfflineSim: true,
	})
	reqReal := httptest.NewRequest(http.MethodPost, "/api/v1/quant/intents/propose", bytes.NewReader(realBody))
	reqReal.Header.Set("Authorization", "Bearer test-token")
	recReal := httptest.NewRecorder()
	handler.ServeHTTP(recReal, reqReal)
	if recReal.Code != http.StatusCreated {
		t.Fatalf("expected 201 for real propose, got %d: %s", recReal.Code, recReal.Body.String())
	}
	var realIt ledger.OrderIntent
	if err := json.Unmarshal(recReal.Body.Bytes(), &realIt); err != nil {
		t.Fatal(err)
	}
	if realIt.Status != "PENDING" {
		t.Fatalf("expected REAL intent to remain PENDING, got %s", realIt.Status)
	}

	// 3. POST /api/v1/client/diag accepts & redacts entries, and caps batch at 20.
	batch := make([]diag.Entry, 0, 22)
	for i := 0; i < 22; i++ {
		batch = append(batch, diag.Entry{
			Level:  diag.LevelWarn,
			Source: diag.SourceClientAndroid,
			Module: "capital_store",
			Code:   "QUOTE_ERR",
			Detail: "token=supersecret failed",
		})
	}
	diagBody, _ := json.Marshal(map[string]any{"entries": batch})
	reqDiag := httptest.NewRequest(http.MethodPost, "/api/v1/client/diag", bytes.NewReader(diagBody))
	reqDiag.Header.Set("Authorization", "Bearer test-token")
	recDiag := httptest.NewRecorder()
	handler.ServeHTTP(recDiag, reqDiag)
	if recDiag.Code != http.StatusOK {
		t.Fatalf("expected 200 for client diag, got %d: %s", recDiag.Code, recDiag.Body.String())
	}
	var diagResp map[string]int
	if err := json.Unmarshal(recDiag.Body.Bytes(), &diagResp); err != nil {
		t.Fatal(err)
	}
	if diagResp["accepted"] != 20 || diagResp["dropped"] != 2 {
		t.Fatalf("expected accepted=20 dropped=2, got %+v", diagResp)
	}

	// 4. GET /api/v1/diag/summary?hours=24&format=md returns redacted Markdown.
	reqSum := httptest.NewRequest(http.MethodGet, "/api/v1/diag/summary?hours=24&format=md", nil)
	reqSum.Header.Set("Authorization", "Bearer test-token")
	recSum := httptest.NewRecorder()
	handler.ServeHTTP(recSum, reqSum)
	if recSum.Code != http.StatusOK {
		t.Fatalf("expected 200 for diag summary md, got %d", recSum.Code)
	}
	md := recSum.Body.String()
	if !strings.Contains(md, "QUOTE_ERR") || strings.Contains(md, "supersecret") {
		t.Fatalf("unexpected markdown summary:\n%s", md)
	}
}
