package obs

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests",
		Help: "HTTP requests handled by matching-engine.",
	}, []string{"method", "path", "status"})

	MatchesSubmitted = promauto.NewCounter(prometheus.CounterOpts{
		Name: "matches_submitted",
		Help: "Matches accepted by trade-api. Replays are counted.",
	})

	MatchSubmitErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "match_submit_errors",
		Help: "Match submissions that trade-api rejected or that failed in transport.",
	})

	OpenOrders = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "matching_open_orders",
		Help: "Open orders currently resting in memory.",
	})
)
