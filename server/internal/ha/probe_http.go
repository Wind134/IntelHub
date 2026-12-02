package ha

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"intel-hub/internal/model"
)

// HTTPProber probes public and wg0 HTTP health endpoints with bounded timeouts.
type HTTPProber struct {
	client *http.Client
}

// NewHTTPProber constructs an HTTP prober with the supplied request timeout.
func NewHTTPProber(timeout time.Duration) *HTTPProber {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &HTTPProber{
		client: &http.Client{Timeout: timeout},
	}
}

// Probe performs a single GET check and parses HealthReport JSON when available.
func (p *HTTPProber) Probe(ctx context.Context, targetURL string) model.ProbeSnapshot {
	started := time.Now()
	snap := model.ProbeSnapshot{CheckedAt: started.Unix()}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		snap.Error = err.Error()
		snap.LatencyMS = time.Since(started).Milliseconds()
		return snap
	}

	resp, err := p.client.Do(req)
	snap.LatencyMS = time.Since(started).Milliseconds()
	if err != nil {
		snap.Error = err.Error()
		return snap
	}
	defer resp.Body.Close()

	snap.StatusCode = resp.StatusCode
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snap.Error = fmt.Sprintf("http %d", resp.StatusCode)
		return snap
	}

	var report model.HealthReport
	if err := json.Unmarshal(body, &report); err == nil && report.Service != "" {
		snap.Report = &report
		if !report.OK {
			snap.Error = "health report ok=false"
			return snap
		}
	}

	snap.OK = true
	return snap
}
