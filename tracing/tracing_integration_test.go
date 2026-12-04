//go:build integration

package tracing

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
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestSetupOnWithEndpoint(t *testing.T) {
	itest.Test(t)
	restoreGlobals(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")

	shutdown := Setup(context.Background(), identity.New("tracetest"))
	assert.True(t, Enabled(), "not Enabled with the variable set")
	require.IsType(t, &sdktrace.TracerProvider{}, otel.GetTracerProvider())
	assert.ElementsMatch(t, []string{"baggage", "traceparent", "tracestate"}, otel.GetTextMapPropagator().Fields(), "propagator fields")
	_, span := otel.Tracer("t").Start(context.Background(), "x")
	span.End()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Nothing listens on port 1, so the flush fails; the shutdown must still return in time.
	start := time.Now()
	_ = shutdown(ctx)
	assert.LessOrEqual(t, time.Since(start), 3*time.Second, "shutdown time")
}

func TestSetupSendsOTLPOverHTTP(t *testing.T) {
	itest.Test(t)
	restoreGlobals(t)
	srv, got := otlpReceiver(t, "/v1/traces")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)

	shutdown := Setup(context.Background(), identity.New("tracetest"))
	_, span := otel.Tracer("t").Start(context.Background(), "x")
	span.End()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, shutdown(ctx))
	assert.Equal(t, int32(1), got.Load(), "POSTs to /v1/traces with a protobuf body")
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
	shutdown := Setup(context.Background(), identity.New("tracetest"))
	var handled []error
	var mu sync.Mutex
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		mu.Lock()
		defer mu.Unlock()
		handled = append(handled, err)
	}))
	_, span := otel.Tracer("t").Start(context.Background(), "x")
	span.End()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := shutdown(ctx)
	mu.Lock()
	defer mu.Unlock()
	require.Error(t, errors.Join(append(handled, err)...), "nothing listens on port 1")
	assert.ErrorIs(t, errors.Join(append(handled, err)...), syscall.ECONNREFUSED)
}
