package metrics

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.uber.org/goleak"

	"github.com/AndreiD108/d108-go/identity"
)

func restoreGlobals(t *testing.T) {
	t.Helper()
	mp, eh := otel.GetMeterProvider(), otel.GetErrorHandler()
	t.Cleanup(func() {
		otel.SetMeterProvider(mp)
		otel.SetErrorHandler(eh)
	})
}

func TestSetupOffWithoutEndpoint(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	restoreGlobals(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	otel.SetMeterProvider(noop.NewMeterProvider())

	shutdown := Setup(context.Background(), identity.New("metrictest"))
	assert.False(t, Enabled(), "Enabled with the variable unset")
	assert.IsNotType(t, &sdkmetric.MeterProvider{}, otel.GetMeterProvider(), "an SDK provider was installed")
	assert.NoError(t, shutdown(context.Background()))
}
