package obs

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	CheckpointSlot = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "indexer_checkpoint_slot",
		Help: "Last finalized slot fully written by the indexer.",
	})

	LagSlots = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "indexer_lag_slots",
		Help: "Finalized slot minus the indexer checkpoint.",
	})

	EventsWritten = promauto.NewCounter(prometheus.CounterOpts{
		Name: "indexer_events_written",
		Help: "chain_events rows inserted. Conflicts are not counted.",
	})

	UnparsedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "indexer_unparsed_total",
		Help: "Settlement program transactions stored as unparsed_settlement_tx.",
	})

	ChainRPCErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "chain_rpc_errors",
		Help: "Solana RPC failures by method and endpoint.",
	}, []string{"method", "endpoint"})
)
