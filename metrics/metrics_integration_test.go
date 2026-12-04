//go:build integration

package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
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

func TestSetupSendsOTLPOverHTTP(t *testing.T) {
	itest.Test(t)
	restoreGlobals(t)
	srv, got := otlpReceiver(t, "/v1/metrics")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)

	shutdown := Setup(context.Background(), identity.New("metrictest"))
	counter, err := otel.Meter("t").Int64Counter("hits")
	require.NoError(t, err)
	counter.Add(context.Background(), 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, shutdown(ctx))
	assert.Equal(t, int32(1), got.Load(), "POSTs to /v1/metrics with a protobuf body")
}

// otlpReceiver counts the OTLP/HTTP requests sent to path with a protobuf body.
func otlpReceiver(t *testing.T, path string) (*httptest.Server, *atomic.Int32) {
	var got atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == path && r.Header.Get("Content-Type") == "application/x-protobuf" {
			got.Add(1)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

// The error handler logs a refused connection at the default endpoint at DEBUG; that needs the
// exporter's error to unwrap to ECONNREFUSED.
func TestRefusedExportUnwrapsToECONNREFUSED(t *testing.T) {
	itest.Test(t)
	restoreGlobals(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	shutdown := Setup(context.Background(), identity.New("metrictest"))
	var handled []error
	var mu sync.Mutex
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		mu.Lock()
		defer mu.Unlock()
		handled = append(handled, err)
	}))
	c, _ := otel.Meter("m").Int64Counter("c")
	c.Add(context.Background(), 1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := shutdown(ctx)
	mu.Lock()
	defer mu.Unlock()
	require.Error(t, errors.Join(append(handled, err)...), "nothing listens on port 1")
	assert.ErrorIs(t, errors.Join(append(handled, err)...), syscall.ECONNREFUSED)
}
