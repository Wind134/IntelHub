package quant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"intel-hub/internal/ledger"
)

// HTTPBrokerAdapter bridges Go's Gateway to an isolated execution sidecar (e.g. deploy/broker-futu or Freqtrade)
// over loopback HTTP with explicit Bearer token authentication and strict TrdEnv verification.
type HTTPBrokerAdapter struct {
	name        string
	baseURL     string
	bearerToken string
	client      *http.Client
}

// NewHTTPBrokerAdapter creates a sidecar adapter pointing at baseURL.
func NewHTTPBrokerAdapter(name, baseURL, bearerToken string) *HTTPBrokerAdapter {
	return &HTTPBrokerAdapter{
		name:        strings.TrimSpace(name),
		baseURL:     strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		bearerToken: strings.TrimSpace(bearerToken),
		client:      &http.Client{Timeout: 8 * time.Second},
	}
}

func (a *HTTPBrokerAdapter) Name() string {
	if a.name == "" {
		return "http-sidecar"
	}
	return a.name
}

func (a *HTTPBrokerAdapter) doJSON(ctx context.Context, method, path string, reqBody any, respOut any) error {
	if a.baseURL == "" {
		return fmt.Errorf("%s baseURL not configured", a.Name())
	}
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+a.bearerToken)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(rawResp))
		if len(msg) > 256 {
			msg = msg[:256]
		}
		return fmt.Errorf("%s HTTP %d: %s", a.Name(), resp.StatusCode, msg)
	}
	if respOut != nil && len(rawResp) > 0 {
		if err := json.Unmarshal(rawResp, respOut); err != nil {
			return fmt.Errorf("%s decode response: %w", a.Name(), err)
		}
	}
	return nil
}

func (a *HTTPBrokerAdapter) LiveMode(ctx context.Context) (dryRun bool, trdEnv string, err error) {
	var res struct {
		DryRun bool   `json:"dry_run"`
		TrdEnv string `json:"trd_env"`
	}
	if err := a.doJSON(ctx, http.MethodGet, "/trd-env", nil, &res); err != nil {
		return false, "", err
	}
	return res.DryRun, strings.ToUpper(strings.TrimSpace(res.TrdEnv)), nil
}

func (a *HTTPBrokerAdapter) SubmitLimitOrder(ctx context.Context, intent ledger.OrderIntent) (string, error) {
	var res struct {
		BrokerOrderID string `json:"broker_order_id"`
	}
	if err := a.doJSON(ctx, http.MethodPost, "/orders/limit", intent, &res); err != nil {
		return "", err
	}
	return strings.TrimSpace(res.BrokerOrderID), nil
}

func (a *HTTPBrokerAdapter) FetchOrderStatus(ctx context.Context, brokerOrderID string) (OrderExecutionStatus, error) {
	id := strings.TrimSpace(brokerOrderID)
	if id == "" {
		return OrderExecutionStatus{}, fmt.Errorf("broker order id required")
	}
	var res OrderExecutionStatus
	if err := a.doJSON(ctx, http.MethodGet, "/orders/"+url.PathEscape(id), nil, &res); err != nil {
		return OrderExecutionStatus{}, err
	}
	if res.BrokerOrderID == "" {
		res.BrokerOrderID = id
	}
	return res, nil
}

func (a *HTTPBrokerAdapter) CancelAllOrders(ctx context.Context) error {
	return a.doJSON(ctx, http.MethodPost, "/orders/cancel-all", map[string]any{}, nil)
}

func (a *HTTPBrokerAdapter) FetchAccountState(ctx context.Context) (float64, map[string]float64, error) {
	var res struct {
		Equity    float64            `json:"equity"`
		Positions map[string]float64 `json:"positions"`
	}
	if err := a.doJSON(ctx, http.MethodGet, "/account/state", nil, &res); err != nil {
		return 0, nil, err
	}
	if res.Positions == nil {
		res.Positions = map[string]float64{}
	}
	return res.Equity, res.Positions, nil
}

// FutuHealthStatus describes live sidecar OpenD connectivity, captcha, LV1 entitlements, and quota usage.
type FutuHealthStatus struct {
	OK     bool `json:"ok"`
	TrdEnv struct {
		Enabled         bool   `json:"enabled"`
		TrdEnv          string `json:"trd_env"`
		DryRun          bool   `json:"dry_run"`
		Connected       bool   `json:"connected"`
		OpenDConnected  bool   `json:"opend_connected"`
		CaptchaRequired bool   `json:"captcha_required"`
		LV1HK           bool   `json:"lv1_hk"`
		LV1US           bool   `json:"lv1_us"`
	} `json:"trd_env"`
	Quota struct {
		Used               int `json:"used"`
		TotalUsed          int `json:"total_used"`
		Max                int `json:"max"`
		MaxTotal           int `json:"max_total"`
		TotalLimit         int `json:"total_limit"`
		AvailableEffective int `json:"available_effective"`
		Pinned             int `json:"pinned"`
		Dynamic            int `json:"dynamic"`
		Cooldown           int `json:"cooldown"`
	} `json:"quota"`
}

func (a *HTTPBrokerAdapter) FetchHealth(ctx context.Context) (*FutuHealthStatus, error) {
	var res FutuHealthStatus
	if err := a.doJSON(ctx, http.MethodGet, "/health", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (a *HTTPBrokerAdapter) Subscribe(ctx context.Context, symbols []string, pinned bool) (map[string]any, error) {
	var res map[string]any
	body := map[string]any{
		"symbols": symbols,
		"pinned":  pinned,
	}
	if err := a.doJSON(ctx, http.MethodPost, "/subscribe", body, &res); err != nil {
		return nil, err
	}
	return res, nil
}
