package ha

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

// ProbeServer serves internal wg0-only HA health diagnostics without touching business routers.
type ProbeServer struct {
	cfg       *config.Config
	store     *store.Store
	startedAt time.Time
}

// NewProbeServer constructs the internal probe server handler.
func NewProbeServer(cfg *config.Config, st *store.Store) *ProbeServer {
	return &ProbeServer{
		cfg:       cfg,
		store:     st,
		startedAt: time.Now(),
	}
}

// Handler returns the http.Handler exposing GET /internal/ha/health.
func (s *ProbeServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/ha/health", s.handleHealth)
	return mux
}

func (s *ProbeServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	report := model.HealthReport{
		OK:        true,
		Service:   "intel-hub",
		Role:      s.cfg.NormalizedRole(),
		NodeID:    s.cfg.EffectiveNodeID(),
		ReadOnly:  s.store.IsReadOnly(),
		UptimeSec: int64(time.Since(s.startedAt).Seconds()),
		TS:        time.Now().Unix(),
	}
	if ts, err := s.store.LatestEventTimestamp(ctx); err == nil {
		report.DBLatestTS = ts
	} else {
		report.OK = false
	}

	status := http.StatusOK
	if !report.OK {
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-IntelHub-Node", report.NodeID)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(report)
}
