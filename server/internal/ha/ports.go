package ha

import (
	"context"

	"intel-hub/internal/model"
)

// FenceResult describes whether the primary node was reachable and stopped safely.
type FenceResult struct {
	Reachable bool
	Fenced    bool
	Detail    string
}

// RestoreResult records which snapshot source produced the verified standby DB.
type RestoreResult struct {
	TargetDB string
	Source   string // "litestream" or snapshot path
}

// Prober checks health endpoints without storing state.
type Prober interface {
	Probe(ctx context.Context, url string) model.ProbeSnapshot
}

// Fencer isolates the outgoing primary node to prevent split-brain writes.
type Fencer interface {
	FencePrimary(ctx context.Context) (FenceResult, error)
}

// DBRestorer reconstructs and verifies a consistent SQLite database on the standby node.
type DBRestorer interface {
	RestoreStandbyDB(ctx context.Context) (RestoreResult, error)
}

// ServiceController manages local node service lifecycles.
type ServiceController interface {
	Start(ctx context.Context, unit string) error
	Stop(ctx context.Context, unit string) error
	Restart(ctx context.Context, unit string) error
	IsActive(ctx context.Context, unit string) (bool, error)
}

// DNSUpdater switches public routing records during failover and failback.
type DNSUpdater interface {
	SwitchCNAME(ctx context.Context, targetHost string) error
}

// AlertNotifier dispatches operational alerts for HA transitions.
type AlertNotifier interface {
	SendHAAlertCard(ctx context.Context, level, title, bodyMD string) error
}

// StateRepository persists arbiter finite-state machine snapshots across restarts.
type StateRepository interface {
	Load() (model.HAState, error)
	Save(state model.HAState) error
}
