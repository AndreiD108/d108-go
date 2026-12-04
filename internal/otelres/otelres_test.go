package otelres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/logging"
)

func TestResourceCarriesTheIdentity(t *testing.T) {
	id := identity.New("restest")
	res := New(id)
	got := map[string]string{}
	for _, kv := range res.Attributes() {
		got[string(kv.Key)] = kv.Value.String()
	}
	for k, v := range map[string]string{
		"service.name":           "restest",
		"service.version":        id.Version,
		"service.instance.id":    id.InstanceID,
		"telemetry.sdk.language": "go",
	} {
		assert.Equal(t, v, got[k], k)
	}
	assert.NotEmpty(t, got["process.pid"])
}

func TestEnabledUnlessDisabled(t *testing.T) {
	for value, want := range map[string]bool{"": true, "false": true, "true": false, "TRUE": false, " true ": false, "1": true} {
		t.Setenv(DisabledVar, value)
		assert.Equal(t, want, Enabled(), "%s=%q", DisabledVar, value)
	}
}

func TestDefaultURLOnlyWithoutAnEndpointVariable(t *testing.T) {
	t.Setenv(EndpointVar, "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "")
	assert.Equal(t, "http://127.0.0.1:4318/v1/traces", DefaultURL("traces"))
	assert.Equal(t, "http://127.0.0.1:4318/v1/metrics", DefaultURL("metrics"))
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://collector:4318/v1/traces")
	assert.Empty(t, DefaultURL("traces"), "the signal's own variable must win")
	assert.NotEmpty(t, DefaultURL("metrics"), "the traces variable must not touch metrics")
	t.Setenv(EndpointVar, "http://collector:4318")
	assert.Empty(t, DefaultURL("metrics"), "the shared variable must win")
}

func handlerLine(t *testing.T, err error) string {
	t.Helper()
	t.Setenv("LOG_LEVEL", "debug")
	var buf bytes.Buffer
	log := logging.New(identity.New("restest"), logging.Writer(&buf))
	prev := otel.GetErrorHandler()
	t.Cleanup(func() { otel.SetErrorHandler(prev) })
	SetErrorHandler(logging.NewContext(context.Background(), log))
	otel.Handle(err)
	return buf.String()
}

func TestRefusedAtTheDefaultEndpointIsDebug(t *testing.T) {
	refused := fmt.Errorf("traces export: %w", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)})
	t.Setenv(EndpointVar, "")
	assert.Contains(t, handlerLine(t, refused), `"severity_text":"DEBUG"`, "no agent at the default endpoint")
	assert.Contains(t, handlerLine(t, errors.New("export failed: 400")), `"severity_text":"WARN"`, "other errors at the default endpoint")
	t.Setenv(EndpointVar, "http://collector:4318")
	assert.Contains(t, handlerLine(t, refused), `"severity_text":"WARN"`, "an endpoint set on purpose")
}

func TestErrorHandlerWritesWarnLine(t *testing.T) {
	t.Setenv("LOG_LEVEL", "")
	var buf bytes.Buffer
	log := logging.New(identity.New("restest"), logging.Writer(&buf))
	prev := otel.GetErrorHandler()
	t.Cleanup(func() { otel.SetErrorHandler(prev) })
	SetErrorHandler(logging.NewContext(context.Background(), log))
	otel.Handle(errors.New("export failed"))
	line := buf.String()
	assert.Contains(t, line, `"severity_text":"WARN"`)
	assert.Contains(t, line, `"exception.message":"export failed"`)
}
