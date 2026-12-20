package reconcile

import (
	"context"
	"log/slog"
	"time"

	"reconciler/internal/obs"
)

// Run executes reconciliation rounds until ctx is canceled.
func Run(ctx context.Context, svc *Service, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		interval = 60 * time.Second
	}
	if log == nil {
		log = slog.Default()
	}
	for {
		start := time.Now()
		if err := svc.Round(ctx); err != nil && ctx.Err() == nil {
			log.Error("reconcile round", "err", err)
		}
		obs.RoundSeconds.Observe(time.Since(start).Seconds())
		publishMetrics(ctx, svc)
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func publishMetrics(ctx context.Context, svc *Service) {
	if counts, err := svc.store.CountOpenBreaks(ctx); err == nil {
		obs.SetBreaks(counts)
	}
	if n, err := svc.store.CountFreezes(ctx); err == nil {
		obs.AssetFreezes.Set(float64(n))
	}
}
