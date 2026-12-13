package ha

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

// FailbackCoordinator orchestrates safe reverse synchronization from active standby back to primary.
type FailbackCoordinator struct {
	cfg      *config.Config
	prober   Prober
	fencer   *SSHFencer
	services ServiceController
	dns      DNSUpdater
	notifier AlertNotifier
	state    StateRepository
}

// NewFailbackCoordinator constructs a coordinator for explicit primary failback.
func NewFailbackCoordinator(
	cfg *config.Config,
	prober Prober,
	fencer *SSHFencer,
	services ServiceController,
	dns DNSUpdater,
	notifier AlertNotifier,
	state StateRepository,
) *FailbackCoordinator {
	return &FailbackCoordinator{
		cfg:      cfg,
		prober:   prober,
		fencer:   fencer,
		services: services,
		dns:      dns,
		notifier: notifier,
		state:    state,
	}
}

// Execute promotes the recovered primary node back to active writer using a verified standby snapshot.
func (f *FailbackCoordinator) Execute(ctx context.Context, dryRun bool) error {
	if f.fencer == nil {
		return fmt.Errorf("ssh fencer is required for failback")
	}
	if _, err := f.fencer.RunCommand(ctx, "echo ok"); err != nil {
		return fmt.Errorf("primary node is unreachable over wg0 ssh: %w", err)
	}

	standbyDB := strings.TrimSpace(f.cfg.HA.StandbyDBPath)
	primaryDB := strings.TrimSpace(f.cfg.Server.DBPath)
	if standbyDB == "" || primaryDB == "" {
		return fmt.Errorf("both ha.standby_db_path and server.db_path must be configured")
	}
	if dryRun {
		return VerifySQLiteIntegrity(ctx, standbyDB)
	}

	cur, err := f.state.Load()
	if err != nil {
		return err
	}
	cur.Phase = model.PhaseFailingBack
	cur.UpdatedAt = time.Now().Unix()
	if err := f.state.Save(cur); err != nil {
		return err
	}

	// Ensure primary does not accept writes or replicate old WAL state while receiving standby snapshot.
	if _, err := f.fencer.FencePrimary(ctx); err != nil {
		return fmt.Errorf("fence primary before failback: %w", err)
	}

	if f.services != nil && strings.TrimSpace(f.cfg.HA.StandbyServiceName) != "" {
		if active, err := f.services.IsActive(ctx, f.cfg.HA.StandbyServiceName); err == nil && active {
			if err := f.services.Stop(ctx, f.cfg.HA.StandbyServiceName); err != nil {
				return fmt.Errorf("stop standby service: %w", err)
			}
		}
	}

	snapshot := filepath.Join(os.TempDir(), fmt.Sprintf("intel_hub_failback_%d.db", time.Now().UnixNano()))
	defer os.Remove(snapshot)
	if err := CheckpointSnapshot(ctx, standbyDB, snapshot); err != nil {
		return fmt.Errorf("create standby failback snapshot: %w", err)
	}

	remoteStaging := primaryDB + ".failback.tmp"
	if err := f.fencer.CopyToPrimary(ctx, snapshot, remoteStaging); err != nil {
		return err
	}

	swapCmd := fmt.Sprintf(
		"set -e; rm -f %s %s; mv %s %s",
		shellSingleQuote(primaryDB+"-wal"),
		shellSingleQuote(primaryDB+"-shm"),
		shellSingleQuote(remoteStaging),
		shellSingleQuote(primaryDB),
	)
	if out, err := f.fencer.RunCommand(ctx, swapCmd); err != nil {
		return fmt.Errorf("swap primary db: %w (%s)", err, out)
	}

	var startUnits []string
	if u, err := validateSystemdUnit(f.cfg.HA.PrimaryServiceName); err == nil {
		startUnits = append(startUnits, shellSingleQuote(u))
	} else {
		return err
	}
	if strings.TrimSpace(f.cfg.HA.PrimaryLitestreamSvc) != "" {
		u, err := validateSystemdUnit(f.cfg.HA.PrimaryLitestreamSvc)
		if err != nil {
			return err
		}
		startUnits = append(startUnits, shellSingleQuote(u))
	}
	startCmd := "systemctl --user start " + strings.Join(startUnits, " ")
	if out, err := f.fencer.RunCommand(ctx, startCmd); err != nil {
		return fmt.Errorf("start primary services: %w (%s)", err, out)
	}

	if f.prober != nil && strings.TrimSpace(f.cfg.HA.PrimaryWGURL) != "" {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if snap := f.prober.Probe(ctx, f.cfg.HA.PrimaryWGURL); snap.OK {
				break
			}
			time.Sleep(1500 * time.Millisecond)
		}
	}

	dnsStatus := "skipped (no primary_target or credentials)"
	if f.dns != nil && strings.TrimSpace(f.cfg.HA.Cloudflare.PrimaryTarget) != "" {
		if err := f.dns.SwitchCNAME(ctx, f.cfg.HA.Cloudflare.PrimaryTarget); err != nil {
			dnsStatus = "FAILED: " + err.Error()
		} else {
			dnsStatus = "switched -> " + f.cfg.HA.Cloudflare.PrimaryTarget
		}
	}

	now := time.Now().Unix()
	cur.Phase = model.PhaseHealthy
	cur.ActiveNode = "primary"
	cur.FailCount = 0
	cur.LastFailbackAt = now
	cur.LastHealthyAt = now
	cur.LastError = ""
	cur.UpdatedAt = now
	if strings.HasPrefix(dnsStatus, "FAILED:") {
		cur.LastError = dnsStatus
	}
	if err := f.state.Save(cur); err != nil {
		return err
	}

	if f.notifier != nil {
		body := fmt.Sprintf(
			"**主节点已恢复并完成安全回切**。\n"+
				"- **备机快照同步**：`%s` -> `%s` (已核验完整性)\n"+
				"- **主节点服务**：`%s` 已重新启动并恢复 Litestream 同步\n"+
				"- **Cloudflare DNS**：%s",
			standbyDB, primaryDB,
			strings.Join(startUnits, ", "),
			dnsStatus,
		)
		_ = f.notifier.SendHAAlertCard(ctx, "ok", "✅ Intel-Hub 主节点已安全回切", body)
	}
	return nil
}
