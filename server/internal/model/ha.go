package model

// NodeRole identifies whether an intel-hub instance serves live writes or cold standby.
type NodeRole string

const (
	RolePrimary NodeRole = "primary"
	RoleStandby NodeRole = "standby"
)

// ArbiterPhase tracks the finite-state machine of the HA failover arbiter.
type ArbiterPhase string

const (
	PhaseHealthy       ArbiterPhase = "healthy"
	PhaseDegraded      ArbiterPhase = "degraded"
	PhaseFailingOver   ArbiterPhase = "failing_over"
	PhaseStandbyActive ArbiterPhase = "standby_active"
	PhaseFailingBack   ArbiterPhase = "failing_back"
	PhaseError         ArbiterPhase = "error"
)

// HealthReport is returned by public and internal wg0 health endpoints.
type HealthReport struct {
	OK         bool   `json:"ok"`
	Service    string `json:"service"`
	Role       string `json:"role"`
	NodeID     string `json:"node_id"`
	ReadOnly   bool   `json:"read_only"`
	DBLatestTS int64  `json:"db_latest_ts"`
	UptimeSec  int64  `json:"uptime_sec"`
	TS         int64  `json:"ts"`
}

// ProbeSnapshot captures a single HTTP probe outcome for diagnostics and state persistence.
type ProbeSnapshot struct {
	OK         bool          `json:"ok"`
	StatusCode int           `json:"status_code,omitempty"`
	LatencyMS  int64         `json:"latency_ms"`
	Error      string        `json:"error,omitempty"`
	Report     *HealthReport `json:"report,omitempty"`
	CheckedAt  int64         `json:"checked_at"`
}

// HAState persists arbiter state across restarts to prevent duplicate failovers.
type HAState struct {
	Phase           ArbiterPhase   `json:"phase"`
	ActiveNode      string         `json:"active_node"`
	FailCount       int            `json:"fail_count"`
	LastHealthyAt   int64          `json:"last_healthy_at,omitempty"`
	LastFailoverAt  int64          `json:"last_failover_at,omitempty"`
	LastFailbackAt  int64          `json:"last_failback_at,omitempty"`
	RestoreSource   string         `json:"restore_source,omitempty"`
	LastError       string         `json:"last_error,omitempty"`
	LastPublicProbe *ProbeSnapshot `json:"last_public_probe,omitempty"`
	LastWGProbe     *ProbeSnapshot `json:"last_wg_probe,omitempty"`
	UpdatedAt       int64          `json:"updated_at"`
}
