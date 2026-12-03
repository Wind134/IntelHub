package ha

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

// ArbiterDeps collects Layer-3/4 dependencies injected into the Layer-2 failover arbiter.
type ArbiterDeps struct {
	Prober   Prober
	Fencer   Fencer
	Restorer DBRestorer
	Services ServiceController
	DNS      DNSUpdater
	Notifier AlertNotifier
	State    StateRepository
}

// Arbiter monitors dual-path primary health and promotes standby after sustained failures.
type Arbiter struct {
	cfg  *config.Config
	deps ArbiterDeps
	now  func() time.Time
}

// NewArbiter constructs an HA failover arbiter.
func NewArbiter(cfg *config.Config, deps ArbiterDeps) *Arbiter {
	return &Arbiter{
		cfg:  cfg,
		deps: deps,
		now:  time.Now,
	}
}

// Run loops on ProbeIntervalSec until ctx is canceled.
func (a *Arbiter) Run(ctx context.Context) error {
	interval := time.Duration(a.cfg.HA.ProbeIntervalSec) * time.Second
	if interval <= 0 {
		interval = 60 * time.Second
	}
	log.Printf("[ha-arbiter] started (interval=%s, threshold=%d, public=%q, wg=%q)",
		interval, a.cfg.HA.FailThreshold, a.cfg.HA.PrimaryPublicURL, a.cfg.HA.PrimaryWGURL)

	if err := a.Step(ctx); err != nil {
		log.Printf("[ha-arbiter] initial step error: %v", err)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Printf("[ha-arbiter] stopped: %v", ctx.Err())
			return nil
		case <-ticker.C:
			if err := a.Step(ctx); err != nil {
				log.Printf("[ha-arbiter] step error: %v", err)
			}
		}
	}
}

// Step performs a single dual-path probe and advances the HA state machine deterministically.
func (a *Arbiter) Step(ctx context.Context) error {
	state, err := a.deps.State.Load()
	if err != nil {
		return fmt.Errorf("load ha state: %w", err)
	}

	pubSnap, wgSnap := a.probeDualPath(ctx)
	nowUnix := a.now().Unix()
	state.LastPublicProbe = &pubSnap
	state.LastWGProbe = &wgSnap
	state.UpdatedAt = nowUnix

	anyOK := pubSnap.OK || wgSnap.OK

	if state.Phase == model.PhaseStandbyActive {
		if pubSnap.OK && wgSnap.OK {
			state.LastHealthyAt = nowUnix
			log.Printf("[ha-arbiter] primary probe responded while standby_active; run explicit ha-failback when ready")
		}
		return a.deps.State.Save(state)
	}

	if state.Phase == model.PhaseFailingOver {
		return a.executeFailover(ctx, &state)
	}

	if anyOK {
		if state.FailCount > 0 {
			log.Printf("[ha-arbiter] primary recovered after %d consecutive failure(s) (pub=%v, wg=%v)",
				state.FailCount, pubSnap.OK, wgSnap.OK)
		}
		state.Phase = model.PhaseHealthy
		state.ActiveNode = "primary"
		state.FailCount = 0
		state.LastHealthyAt = nowUnix
		state.LastError = ""
		return a.deps.State.Save(state)
	}

	state.FailCount++
	state.Phase = model.PhaseDegraded
	state.LastError = fmt.Sprintf("public=%q; wg=%q", pubSnap.Error, wgSnap.Error)
	log.Printf("[ha-arbiter] dual-path failure %d/%d (%s)", state.FailCount, a.cfg.HA.FailThreshold, state.LastError)

	if state.FailCount < a.cfg.HA.FailThreshold {
		return a.deps.State.Save(state)
	}

	return a.executeFailover(ctx, &state)
}

func (a *Arbiter) probeDualPath(ctx context.Context) (pub model.ProbeSnapshot, wg model.ProbeSnapshot) {
	timeout := time.Duration(a.cfg.HA.ProbeTimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	pCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var wait sync.WaitGroup
	if strings.TrimSpace(a.cfg.HA.PrimaryPublicURL) != "" {
		wait.Add(1)
		go func() {
			defer wait.Done()
			pub = a.deps.Prober.Probe(pCtx, a.cfg.HA.PrimaryPublicURL)
		}()
	} else {
		pub = model.ProbeSnapshot{Error: "primary_public_url not configured", CheckedAt: a.now().Unix()}
	}

	if strings.TrimSpace(a.cfg.HA.PrimaryWGURL) != "" {
		wait.Add(1)
		go func() {
			defer wait.Done()
			wg = a.deps.Prober.Probe(pCtx, a.cfg.HA.PrimaryWGURL)
		}()
	} else {
		wg = model.ProbeSnapshot{Error: "primary_wg_url not configured", CheckedAt: a.now().Unix()}
	}

	wait.Wait()
	return pub, wg
}

func (a *Arbiter) executeFailover(ctx context.Context, state *model.HAState) error {
	state.Phase = model.PhaseFailingOver
	state.UpdatedAt = a.now().Unix()
	if err := a.deps.State.Save(*state); err != nil {
		return fmt.Errorf("persist failing_over state: %w", err)
	}

	var fenceRes FenceResult
	if a.deps.Fencer != nil {
		res, err := a.deps.Fencer.FencePrimary(ctx)
		fenceRes = res
		if err != nil {
			return a.failAndNotify(ctx, state, "fencing primary aborted failover", err)
		}
	}

	if a.deps.Services != nil && strings.TrimSpace(a.cfg.HA.StandbyServiceName) != "" {
		if active, err := a.deps.Services.IsActive(ctx, a.cfg.HA.StandbyServiceName); err == nil && active {
			if err := a.deps.Services.Stop(ctx, a.cfg.HA.StandbyServiceName); err != nil {
				return a.failAndNotify(ctx, state, "stop standby service before restore", err)
			}
		}
	}

	restoreRes, err := a.deps.Restorer.RestoreStandbyDB(ctx)
	if err != nil {
		return a.failAndNotify(ctx, state, "restore standby sqlite failed", err)
	}

	if a.deps.Services != nil && strings.TrimSpace(a.cfg.HA.StandbyServiceName) != "" {
		if err := a.deps.Services.Start(ctx, a.cfg.HA.StandbyServiceName); err != nil {
			return a.failAndNotify(ctx, state, "start standby service failed", err)
		}
	}

	dnsStatus := "skipped (no standby_target or credentials)"
	if a.deps.DNS != nil && strings.TrimSpace(a.cfg.HA.Cloudflare.StandbyTarget) != "" {
		if err := a.deps.DNS.SwitchCNAME(ctx, a.cfg.HA.Cloudflare.StandbyTarget); err != nil {
			dnsStatus = "FAILED: " + err.Error()
		} else {
			dnsStatus = "switched -> " + a.cfg.HA.Cloudflare.StandbyTarget
		}
	}

	nowUnix := a.now().Unix()
	state.Phase = model.PhaseStandbyActive
	state.ActiveNode = "standby"
	state.FailCount = 0
	state.LastFailoverAt = nowUnix
	state.RestoreSource = restoreRes.Source
	state.UpdatedAt = nowUnix
	if strings.HasPrefix(dnsStatus, "FAILED:") {
		state.LastError = dnsStatus
	} else {
		state.LastError = ""
	}
	if err := a.deps.State.Save(*state); err != nil {
		return err
	}

	body := fmt.Sprintf(
		"**触发原因**：主节点公网与 `wg0` 内网连续 **%d 次** 探测失败。\n"+
			"- **Fencing 结果**：reachable=%v, fenced=%v (%s)\n"+
			"- **SQLite 恢复来源**：`%s` -> `%s` (已通过 `PRAGMA quick_check`)\n"+
			"- **备机服务**：`%s` 已启动接管写流量\n"+
			"- **Cloudflare DNS**：%s\n\n"+
			"> 主节点恢复供电/网络后，请先核查数据并用 `intel-hub ha-failback` 安全回切。",
		a.cfg.HA.FailThreshold,
		fenceRes.Reachable, fenceRes.Fenced, fenceRes.Detail,
		restoreRes.Source, restoreRes.TargetDB,
		a.cfg.HA.StandbyServiceName,
		dnsStatus,
	)
	a.notifySafe(ctx, "critical", "🚨 Intel-Hub 主备自动接管完成（备节点已激活）", body)
	return nil
}

func (a *Arbiter) failAndNotify(ctx context.Context, state *model.HAState, step string, err error) error {
	state.Phase = model.PhaseError
	state.LastError = fmt.Sprintf("%s: %v", step, err)
	state.UpdatedAt = a.now().Unix()
	_ = a.deps.State.Save(*state)

	body := fmt.Sprintf(
		"**故障阶段**：%s\n**错误详情**：`%v`\n\n> 为避免脑裂或数据损坏，自动切换已中止，请人工介入检查主备节点。",
		step, err,
	)
	a.notifySafe(ctx, "critical", "⚠️ Intel-Hub 自动切换中止（需人工介入）", body)
	return err
}

func (a *Arbiter) notifySafe(ctx context.Context, level, title, bodyMD string) {
	if a.deps.Notifier == nil {
		return
	}
	if err := a.deps.Notifier.SendHAAlertCard(ctx, level, title, bodyMD); err != nil {
		log.Printf("[ha-arbiter] feishu notify error: %v", err)
	}
}
