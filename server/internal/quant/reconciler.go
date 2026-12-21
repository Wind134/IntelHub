package quant

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"intel-hub/internal/diag"
	"intel-hub/internal/ledger"
)

const DefaultReconcileInterval = 5 * time.Minute

// Reconciler periodically verifies local shadow ledger equity & positions against live/sim broker adapters.
type Reconciler struct {
	gw       *Gateway
	interval time.Duration
	onDrift  func(context.Context, ledger.ReconcileResult)
}

func NewReconciler(gw *Gateway, interval time.Duration, onDrift func(context.Context, ledger.ReconcileResult)) *Reconciler {
	if interval <= 0 {
		interval = DefaultReconcileInterval
	}
	return &Reconciler{
		gw:       gw,
		interval: interval,
		onDrift:  onDrift,
	}
}

// ReconcileOnce runs an immediate reconciliation pass across all accounts with registered adapters.
func (r *Reconciler) ReconcileOnce(ctx context.Context) ([]ledger.ReconcileResult, error) {
	if r == nil || r.gw == nil || r.gw.ledger == nil {
		return nil, nil
	}
	accounts, err := r.gw.ledger.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}

	results := make([]ledger.ReconcileResult, 0, len(accounts))
	for _, acc := range accounts {
		r.gw.mu.RLock()
		ad := r.gw.adapters[strings.ToLower(acc.Broker)]
		r.gw.mu.RUnlock()
		if ad == nil {
			continue
		}
		if err := r.gw.SyncPendingOrders(ctx, acc.AccountID, ad); err != nil {
			log.Printf("[reconcile] sync pending orders failed account=%s broker=%s err=%v", acc.AccountID, acc.Broker, err)
			diag.Record(diag.Entry{
				Level:     diag.LevelError,
				Source:    diag.SourceServer,
				Module:    "reconciler",
				Code:      "RECONCILE_ERR",
				AccountID: acc.AccountID,
				Detail:    fmt.Sprintf("sync pending orders (%s) failed: %v", acc.Broker, err),
			})
		}
		eq, pos, err := ad.FetchAccountState(ctx)
		if err != nil {
			log.Printf("[reconcile] fetch state failed account=%s broker=%s err=%v", acc.AccountID, acc.Broker, err)
			diag.Record(diag.Entry{
				Level:     diag.LevelError,
				Source:    diag.SourceServer,
				Module:    "reconciler",
				Code:      "RECONCILE_ERR",
				AccountID: acc.AccountID,
				Detail:    fmt.Sprintf("fetch broker state (%s) failed: %v", acc.Broker, err),
			})
			continue
		}
		res, err := r.gw.ledger.ReconcileAccount(ctx, acc.AccountID, eq, pos, 0)
		if err != nil {
			log.Printf("[reconcile] ledger check failed account=%s err=%v", acc.AccountID, err)
			diag.Record(diag.Entry{
				Level:     diag.LevelError,
				Source:    diag.SourceServer,
				Module:    "reconciler",
				Code:      "RECONCILE_ERR",
				AccountID: acc.AccountID,
				Detail:    fmt.Sprintf("ledger reconcile check failed: %v", err),
			})
			continue
		}
		results = append(results, res)
		if !res.Matched {
			log.Printf("[reconcile] DRIFT DETECTED & ACCOUNT FROZEN account=%s summary=%s", acc.AccountID, res.DriftSummary)
			diag.Record(diag.Entry{
				Level:     diag.LevelError,
				Source:    diag.SourceServer,
				Module:    "reconciler",
				Code:      "RECONCILE_DRIFT",
				AccountID: acc.AccountID,
				Detail:    res.DriftSummary,
			})
			if r.onDrift != nil {
				r.onDrift(ctx, res)
			}
		}
	}
	return results, nil
}

// Start launches the 5-minute background reconciliation ticker until ctx is cancelled.
func (r *Reconciler) Start(ctx context.Context) {
	if r == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(r.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				_, _ = r.ReconcileOnce(cctx)
				cancel()
			}
		}
	}()
}
