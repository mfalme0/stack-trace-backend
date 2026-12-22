package platform

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.21.0"
	"go.opentelemetry.io/otel/trace"
)

func InitTracing(ctx context.Context, cfg TelemetryConfig) (*trace.TracerProvider, *metric.MeterProvider, error) {
	var tracerProvider *trace.TracerProvider
	var meterProvider *metric.MeterProvider

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceVersion("0.1.0"),
		),
	)
	if err != nil {
		return nil, nil, err
	}

	// Initialize tracing
	if cfg.TracingEnabled && cfg.OTLPEndpoint != "" {
		traceExporter, err := otlptracegrpc.New(ctx,
			otlptracegrpc.WithEndpoint(cfg.OTLPEndpoint),
			otlptracegrpc.WithInsecure(),
		)
		if err != nil {
			return nil, nil, err
		}

		tracerProvider = trace.NewTracerProvider(
			trace.WithBatcher(traceExporter),
			trace.WithResource(res),
			trace.WithSampler(trace.ParentBased(trace.TraceIDRatioBased(cfg.SampleRate))),
		)
		otel.SetTracerProvider(tracerProvider)
	}

	// Initialize metrics
	if cfg.MetricsEnabled {
		var readers []metric.Reader

		if cfg.OTLPEndpoint != "" {
			metricExporter, err := otlpmetricgrpc.New(ctx,
				otlpmetricgrpc.WithEndpoint(cfg.OTLPEndpoint),
				otlpmetricgrpc.WithInsecure(),
			)
			if err != nil {
				return nil, nil, err
			}
			readers = append(readers, metric.NewPeriodicReader(metricExporter))
		}

		// Prometheus exporter for local scraping
		promExporter, err := prometheus.New()
		if err != nil {
			return nil, nil, err
		}
		readers = append(readers, promExporter)

		meterProvider = metric.NewMeterProvider(
			metric.WithResource(res),
			metric.WithReaders(readers...),
		)
		otel.SetMeterProvider(meterProvider)
	}

	// Set global propagator
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	return tracerProvider, meterProvider, nil
}

func StartSpan(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	return otel.Tracer("stacktrace").Start(ctx, name, opts...)
}

func RecordMetric(ctx context.Context, name string, value float64, attrs ...attribute.KeyValue) {
	meter := otel.Meter("stacktrace")
	counter, _ := meter.Float64Counter(name)
	counter.Add(ctx, value, metric.WithAttributes(attrs...))
}

func RecordHistogram(ctx context.Context, name string, value float64, attrs ...attribute.KeyValue) {
	meter := otel.Meter("stacktrace")
	histogram, _ := meter.Float64Histogram(name)
	histogram.Record(ctx, value, metric.WithAttributes(attrs...))
}

// HTTPMiddleware adds tracing to HTTP requests
func TracingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := StartSpan(ctx, r.Method+" "+r.URL.Path,
			trace.WithAttributes(
				semconv.HTTPMethod(r.Method),
				semconv.HTTPTarget(r.URL.Path),
			),
		)
		defer span.End()

		// Inject trace context into response headers
		otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(w.Header()))

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}