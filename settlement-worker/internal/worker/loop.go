package worker

import (
	"context"
	"log/slog"
	"time"

	"settlement-worker/internal/obs"
	"settlement-worker/internal/settlement"
	"settlement-worker/internal/store"
)

// Run executes the submit and confirm loops until ctx is canceled.
func Run(ctx context.Context, svc *settlement.Service, db *store.Store, idle time.Duration, log *slog.Logger) {
	if idle <= 0 {
		idle = time.Second
	}
	metrics := time.NewTicker(10 * time.Second)
	defer metrics.Stop()
	for {
		worked := false
		if ok, err := svc.SubmitOnce(ctx); err != nil {
			log.Error("submit loop", "err", err)
		} else if ok {
			worked = true
		}
		if ok, err := svc.ConfirmOnce(ctx); err != nil {
			log.Error("confirm loop", "err", err)
		} else if ok {
			worked = true
		}
		select {
		case <-ctx.Done():
			return
		case <-metrics.C:
			publishMetrics(ctx, db)
		default:
		}
		if !worked {
			timer := time.NewTimer(idle)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

func publishMetrics(ctx context.Context, db *store.Store) {
	counts, err := db.CountByStatus(ctx)
	if err == nil {
		for _, status := range []string{"PERSISTED", "SIGNED", "BROADCAST", "CONFIRMING", "FINALIZED", "FAILED", "RECONCILE"} {
			obs.SettlementStatus.WithLabelValues(status).Set(float64(counts[status]))
		}
	}
	if n, err := db.FreeNonces(ctx); err == nil {
		obs.NoncePoolFree.Set(float64(n))
	}
}
