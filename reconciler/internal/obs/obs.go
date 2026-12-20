package obs

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	Breaks = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "reconcile_breaks",
		Help: "Open reconciliation breaks by type.",
	}, []string{"type"})

	AssetFreezes = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "asset_freezes",
		Help: "Assets currently frozen from new settlement broadcasts.",
	})

	RoundSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "reconcile_round_seconds",
		Help:    "Duration of one reconciliation round.",
		Buckets: prometheus.DefBuckets,
	})

	ChainRPCErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "chain_rpc_errors",
		Help: "Solana RPC failures by method and endpoint.",
	}, []string{"method", "endpoint"})
)

var breakTypes = []string{
	"DB_OPEN_CHAIN_FINAL",
	"DB_FINAL_CHAIN_MISSING",
	"AMOUNT_MISMATCH",
	"SIG_WITHOUT_EXECUTION",
	"STUCK_UNKNOWN",
}

func SetBreaks(counts map[string]int) {
	for _, kind := range breakTypes {
		Breaks.WithLabelValues(kind).Set(float64(counts[kind]))
	}
}
