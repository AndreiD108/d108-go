package otelres

import (
	"bytes"
	"context"
	"errors"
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

func TestEnabledFollowsTheEndpointVariable(t *testing.T) {
	t.Setenv(EndpointVar, "")
	assert.False(t, Enabled(), "enabled with the variable empty")
	t.Setenv(EndpointVar, "http://127.0.0.1:4318")
	assert.True(t, Enabled(), "disabled with the variable set")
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
