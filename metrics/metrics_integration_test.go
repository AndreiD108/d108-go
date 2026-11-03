//go:build integration

package metrics

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestSetupOnWithEndpoint(t *testing.T) {
	itest.Test(t)
	restoreGlobals(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")

	shutdown := Setup(context.Background(), identity.New("metrictest"))
	require.IsType(t, &sdkmetric.MeterProvider{}, otel.GetMeterProvider())
	counter, err := otel.Meter("t").Int64Counter("hits")
	require.NoError(t, err)
	counter.Add(context.Background(), 1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_ = shutdown(ctx)
	assert.LessOrEqual(t, time.Since(start), 3*time.Second, "shutdown time")
}
