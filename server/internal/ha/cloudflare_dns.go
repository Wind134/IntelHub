package ha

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

	"intel-hub/internal/config"
)

const defaultCloudflareAPIBase = "https://api.cloudflare.com/client/v4"

// CloudflareDNSUpdater updates proxied CNAME records via Cloudflare API v4.
type CloudflareDNSUpdater struct {
	cfg     config.CloudflareDNSConfig
	baseURL string
	client  *http.Client
}

// NewCloudflareDNSUpdater constructs an updater backed by Cloudflare API v4.
func NewCloudflareDNSUpdater(cfg config.CloudflareDNSConfig, client *http.Client) *CloudflareDNSUpdater {
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	return &CloudflareDNSUpdater{
		cfg:     cfg,
		baseURL: defaultCloudflareAPIBase,
		client:  client,
	}
}

// Configured reports whether minimum credentials and record settings are present.
func (u *CloudflareDNSUpdater) Configured() bool {
	return strings.TrimSpace(u.cfg.APIToken) != "" &&
		strings.TrimSpace(u.cfg.ZoneID) != "" &&
		len(u.cfg.RecordNames) > 0
}

type cfRecord struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	TTL     int    `json:"ttl"`
}

type cfAPIResponse struct {
	Success bool            `json:"success"`
	Errors  json.RawMessage `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

// SwitchCNAME updates all configured CNAME records to point at targetHost.
func (u *CloudflareDNSUpdater) SwitchCNAME(ctx context.Context, targetHost string) error {
	targetHost = strings.TrimSpace(targetHost)
	if !u.Configured() {
		return fmt.Errorf("cloudflare dns is not fully configured")
	}
	if targetHost == "" {
		return fmt.Errorf("cloudflare cname target host is empty")
	}

	proxied := true
	if u.cfg.Proxied != nil {
		proxied = *u.cfg.Proxied
	}
	ttl := u.cfg.TTL
	if ttl <= 0 {
		ttl = 1
	}

	for _, rawName := range u.cfg.RecordNames {
		name := strings.TrimSpace(rawName)
		if name == "" {
			continue
		}
		rec, err := u.findCNAME(ctx, name)
		if err != nil {
			return fmt.Errorf("lookup cname %s: %w", name, err)
		}
		if strings.EqualFold(strings.TrimSuffix(rec.Content, "."), strings.TrimSuffix(targetHost, ".")) && rec.Proxied == proxied {
			continue
		}
		if err := u.updateCNAME(ctx, rec.ID, name, targetHost, ttl, proxied); err != nil {
			return fmt.Errorf("update cname %s: %w", name, err)
		}
	}
	return nil
}

func (u *CloudflareDNSUpdater) findCNAME(ctx context.Context, recordName string) (cfRecord, error) {
	endpoint := fmt.Sprintf("%s/zones/%s/dns_records?type=CNAME&name=%s",
		strings.TrimRight(u.baseURL, "/"),
		url.PathEscape(strings.TrimSpace(u.cfg.ZoneID)),
		url.QueryEscape(recordName),
	)
	var records []cfRecord
	if err := u.doJSON(ctx, http.MethodGet, endpoint, nil, &records); err != nil {
		return cfRecord{}, err
	}
	if len(records) == 0 {
		return cfRecord{}, fmt.Errorf("no CNAME record found for %s", recordName)
	}
	return records[0], nil
}

func (u *CloudflareDNSUpdater) updateCNAME(ctx context.Context, id, name, target string, ttl int, proxied bool) error {
	endpoint := fmt.Sprintf("%s/zones/%s/dns_records/%s",
		strings.TrimRight(u.baseURL, "/"),
		url.PathEscape(strings.TrimSpace(u.cfg.ZoneID)),
		url.PathEscape(id),
	)
	payload := map[string]any{
		"type":    "CNAME",
		"name":    name,
		"content": target,
		"ttl":     ttl,
		"proxied": proxied,
	}
	return u.doJSON(ctx, http.MethodPut, endpoint, payload, nil)
}

func (u *CloudflareDNSUpdater) doJSON(ctx context.Context, method, endpoint string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(u.cfg.APIToken))
	req.Header.Set("Content-Type", "application/json")

	resp, err := u.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("cloudflare http %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}

	var parsed cfAPIResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return fmt.Errorf("decode cloudflare response: %w", err)
	}
	if !parsed.Success {
		return fmt.Errorf("cloudflare api failed: %s", strings.TrimSpace(string(parsed.Errors)))
	}
	if out != nil && len(parsed.Result) > 0 {
		if err := json.Unmarshal(parsed.Result, out); err != nil {
			return fmt.Errorf("decode cloudflare result: %w", err)
		}
	}
	return nil
}
