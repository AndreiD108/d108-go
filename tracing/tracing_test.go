package tracing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"

	"github.com/AndreiD108/d108-go/identity"
)

func restoreGlobals(t *testing.T) {
	t.Helper()
	tp, prop, eh := otel.GetTracerProvider(), otel.GetTextMapPropagator(), otel.GetErrorHandler()
	t.Cleanup(func() {
		otel.SetTracerProvider(tp)
		otel.SetTextMapPropagator(prop)
		otel.SetErrorHandler(eh)
	})
}

func TestSetupOffWithoutEndpoint(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	restoreGlobals(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	otel.SetTracerProvider(noop.NewTracerProvider())

	shutdown := Setup(context.Background(), identity.New("tracetest"))
	assert.False(t, Enabled(), "Enabled with the variable unset")
	assert.IsNotType(t, &sdktrace.TracerProvider{}, otel.GetTracerProvider(), "an SDK provider was installed")
	assert.NoError(t, shutdown(context.Background()))
}
