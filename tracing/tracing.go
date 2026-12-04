// Package tracing turns the OTel trace SDK on, sending to the local agent unless
// OTEL_EXPORTER_OTLP_ENDPOINT names another endpoint; OTEL_SDK_DISABLED=true leaves it a no-op. The resource comes from the identity, so spans and lines share
// service.name, service.version and service.instance.id.
//
//	shutdown := tracing.Setup(ctx, id)
//	defer shutdown(ctx)
package tracing

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/otelres"
)

// Setup installs the global TracerProvider and the W3C propagators unless OTEL_SDK_DISABLED
// is true: OTLP over HTTP with protobuf bodies to http://127.0.0.1:4318 or the endpoint the
// OTEL_EXPORTER_OTLP_* variables name (the exporter reads them), a batch processor, the sampler from OTEL_TRACES_SAMPLER
// (default: parent-based, always on). SDK errors go to the logger in ctx as WARN lines. The
// returned function flushes and stops the provider within ctx's deadline; it returns nil when
// the SDK is off. Setup never fails: when the exporter cannot be built the SDK stays off and
// the error is logged through the same handler.
func Setup(ctx context.Context, id identity.Identity) func(context.Context) error {
	if !otelres.Enabled() {
		return func(context.Context) error { return nil }
	}
	otelres.SetErrorHandler(ctx)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	var opts []otlptracehttp.Option
	if u := otelres.DefaultURL("traces"); u != "" {
		opts = append(opts, otlptracehttp.WithEndpointURL(u))
	}
	exp, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		otel.Handle(err)
		return func(context.Context) error { return nil }
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(otelres.New(id)),
	)
	otel.SetTracerProvider(tp)
	return tp.Shutdown
}

// Enabled reports whether Setup turns the SDK on in this environment.
func Enabled() bool { return otelres.Enabled() }
