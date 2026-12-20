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
	SettlementStatus = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "settlement_status",
		Help: "Current settlement instruction counts by status.",
	}, []string{"status"})

	SettlementFinalizeSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "settlement_finalize_seconds",
		Help:    "Latency from instruction creation to FINALIZED.",
		Buckets: []float64{0.5, 1, 2, 5, 10, 20, 30, 60, 120, 300},
	})

	ChainRPCErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "chain_rpc_errors",
		Help: "Solana RPC failures by method and endpoint.",
	}, []string{"method", "endpoint"})

	NoncePoolFree = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "nonce_pool_free",
		Help: "Free durable nonce accounts.",
	})
)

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

func Start(ctx context.Context, name string) (context.Context, trace.Span) {
	return otel.Tracer("settlement-worker").Start(ctx, name)
}
