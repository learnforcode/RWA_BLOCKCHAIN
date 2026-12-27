package obs

import (
	"context"
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var (
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests",
		Help: "HTTP requests handled by trade-api.",
	}, []string{"method", "path", "status"})

	OrdersCreated = promauto.NewCounter(prometheus.CounterOpts{
		Name: "orders_created",
		Help: "Orders inserted. Idempotent replays are not counted.",
	})

	ExecutionsAccepted = promauto.NewCounter(prometheus.CounterOpts{
		Name: "executions_accepted",
		Help: "Executions inserted with a settlement instruction. Replays are not counted.",
	})

	MatchesAccepted = promauto.NewCounter(prometheus.CounterOpts{
		Name: "matches_accepted",
		Help: "Two-sided matches inserted with one settlement instruction. Replays are not counted.",
	})

	DBTxSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "db_tx_seconds",
		Help:    "Database transaction latency in seconds.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
	}, []string{"op"})
)

// Setup installs a tracer provider when endpoint is set.
// An empty endpoint leaves the global noop provider in place.
func Setup(ctx context.Context, endpoint, service string) (func(context.Context) error, error) {
	if endpoint == "" {
		return func(context.Context) error { return nil }, nil
	}
	exp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint))
	if err != nil {
		return nil, err
	}
	res, err := resource.New(ctx,
		resource.WithAttributes(attribute.String("service.name", service)),
	)
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)
	slog.Info("opentelemetry exporter enabled", "endpoint", endpoint, "service", service)
	return tp.Shutdown, nil
}

// Start begins a span named name.
func Start(ctx context.Context, name string) (context.Context, trace.Span) {
	return otel.Tracer("trade-api").Start(ctx, name)
}
