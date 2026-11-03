//go:build integration

package work

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/itest"
	"github.com/AndreiD108/d108-go/logging"
)

const childMarker = "D108_WORK_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childMarker) != "" {
		child()
		os.Exit(0)
	}
	os.Exit(itest.Main(m))
}

// child writes one command.run to stdout with its own in-memory tracer, so its span is a
// real child of the parent's TRACEPARENT.
func child() {
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(tracetest.NewInMemoryExporter())))
	log := logging.New(identity.New("worktest"), logging.Writer(os.Stdout))
	_, end := Command(context.Background(), log, "child", nil)
	end(nil)
}

// TestEnvRoundTripThroughChildProcess runs the test binary as a child with work.Env in its
// environment and checks the child's command.run continues the parent's trace.
func TestEnvRoundTripThroughChildProcess(t *testing.T) {
	itest.Test(t)
	withTracer(t)
	t.Setenv(EnvTraceparent, "")
	log, _ := newLog(t)
	ctx, end := Command(context.Background(), log, "parent", nil)
	defer end(nil)
	parentSC := trace.SpanContextFromContext(ctx)

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), childMarker+"=1")
	cmd.Env = append(cmd.Env, Env(ctx)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, "child:\n%s\n%s", out, stderr.String())
	var line map[string]any
	for _, raw := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(raw, `{"timestamp"`) {
			var buf bytes.Buffer
			buf.WriteString(raw)
			line = lastLine(t, &buf)
		}
	}
	require.NotNil(t, line, "no line in child output:\n%s", out)
	want(t, line, "event_name", "command.run")
	want(t, line, "command", "child")
	want(t, line, "trace_id", parentSC.TraceID().String())
	assert.NotEqual(t, parentSC.SpanID().String(), line["span_id"], "child span_id equals the parent's")
}
