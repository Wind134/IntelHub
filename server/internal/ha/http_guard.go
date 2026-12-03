package ha

import (
	"encoding/json"
	"net/http"

	"intel-hub/internal/config"
)

// WithStandbyReadOnlyMiddleware tags every response with the serving node ID and rejects writes on read-only standbys.
func WithStandbyReadOnlyMiddleware(cfg *config.Config, readOnly bool, next http.Handler) http.Handler {
	nodeID := "primary"
	if cfg != nil {
		nodeID = cfg.EffectiveNodeID()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-IntelHub-Node", nodeID)
		if readOnly {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":    false,
					"error": "standby node is read-only",
					"node":  nodeID,
				})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
