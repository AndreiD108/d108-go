package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/logging"
)

func newLog(t *testing.T) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("LOG_OUTPUT", "")
	var buf bytes.Buffer
	return logging.New(identity.New("worktest"), logging.Writer(&buf)), &buf
}

// lines decodes every JSON line in buf, numbers as json.Number.
func lines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var m map[string]any
		require.NoError(t, dec.Decode(&m), "decode %s", raw)
		out = append(out, m)
	}
	return out
}

func lastLine(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	all := lines(t, buf)
	require.NotEmpty(t, all, "nothing was written")
	return all[len(all)-1]
}

func want(t *testing.T, got map[string]any, key string, value any) {
	t.Helper()
	g, ok := got[key]
	if !assert.True(t, ok, "%s missing in %v", key, got) {
		return
	}
	if n, isNum := g.(json.Number); isNum {
		g = n.String()
	}
	assert.Equal(t, value, g, key)
}

func absent(t *testing.T, got map[string]any, keys ...string) {
	t.Helper()
	for _, k := range keys {
		assert.NotContains(t, got, k)
	}
}

// withTracer installs an in-memory exporter as the global provider for the test.
func withTracer(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(prev)
		_ = tp.Shutdown(context.Background())
	})
	return exp
}

func TestCommandRunOK(t *testing.T) {
	log, buf := newLog(t)
	ctx, end := Command(context.Background(), log, "index rebuild", []string{"--force", "--verbose"})
	Add(ctx, "index.size", 12)
	log.InfoContext(ctx, "working")
	end(nil)

	all := lines(t, buf)
	require.Len(t, all, 2, buf.String())
	want(t, all[0], "body", "working")
	want(t, all[0], "command", "index rebuild")
	want(t, all[0], "index.size", "12")
	absent(t, all[0], "trace_id", "span_id")

	run := all[1]
	want(t, run, "event_name", "command.run")
	want(t, run, "severity_text", "INFO")
	want(t, run, "command", "index rebuild")
	want(t, run, "args.flags", "--force --verbose")
	want(t, run, "exit_code", "0")
	want(t, run, "outcome", "ok")
	want(t, run, "index.size", "12")
	assert.IsType(t, json.Number(""), run["duration_ms"], "duration_ms")
	absent(t, run, "error.type", "exception.type", "exception.message", "trace_id")
}

func TestCommandRunError(t *testing.T) {
	log, buf := newLog(t)
	_, end := Command(context.Background(), log, "sync", nil)
	end(failure.New(failure.Remote, "the server said no", "retry"))
	run := lastLine(t, buf)
	want(t, run, "severity_text", "ERROR")
	want(t, run, "args.flags", "")
	want(t, run, "exit_code", "7")
	want(t, run, "outcome", "error")
	want(t, run, "error.type", "remote")
	want(t, run, "exception.type", "failure.Error")
	want(t, run, "exception.message", "remote: the server said no")
}

func TestCommandRunUnclassifiedError(t *testing.T) {
	log, buf := newLog(t)
	_, end := Command(context.Background(), log, "sync", nil)
	end(errors.New("boom"))
	run := lastLine(t, buf)
	want(t, run, "exit_code", "1")
	want(t, run, "error.type", "internal")
	want(t, run, "exception.message", "boom")
}

func TestCommandRunCancelled(t *testing.T) {
	log, buf := newLog(t)
	_, end := Command(context.Background(), log, "tail", nil)
	end(context.Canceled)
	run := lastLine(t, buf)
	want(t, run, "severity_text", "WARN")
	want(t, run, "exit_code", "130")
	want(t, run, "outcome", "cancelled")
	want(t, run, "error.type", "cancelled")
	absent(t, run, "exception.type", "exception.message")
}

func TestCommandEndOnce(t *testing.T) {
	log, buf := newLog(t)
	_, end := Command(context.Background(), log, "x", nil)
	end(nil)
	end(errors.New("again"))
	assert.Len(t, lines(t, buf), 1)
}

func TestAddOutsideUnitDoesNothing(t *testing.T) {
	log, buf := newLog(t)
	ctx := context.Background()
	Add(ctx, "k", "v")
	AddAll(ctx, slog.String("k2", "v2"))
	log.InfoContext(ctx, "x")
	absent(t, lastLine(t, buf), "k", "k2")
}

func TestCommandContinuesTraceparentFromEnv(t *testing.T) {
	exp := withTracer(t)
	const parent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	t.Setenv(EnvTraceparent, parent)
	t.Setenv(EnvTracestate, "vendor=x")
	log, buf := newLog(t)

	ctx, end := Command(context.Background(), log, "child", nil)
	log.InfoContext(ctx, "inside")
	end(nil)

	all := lines(t, buf)
	for _, l := range all {
		want(t, l, "trace_id", "0af7651916cd43dd8448eb211c80319c")
		assert.NotEqual(t, "b7ad6b7169203331", l["span_id"], "want a child span")
		assert.NotEmpty(t, l["span_id"], "want a child span")
	}
	spans := exp.GetSpans()
	require.Len(t, spans, 1)
	sp := spans[0]
	assert.Equal(t, "b7ad6b7169203331", sp.Parent.SpanID().String(), "parent")
	assert.True(t, sp.Parent.IsRemote(), "parent is not remote")
	assert.Equal(t, "vendor=x", sp.SpanContext.TraceState().String(), "tracestate")
	assert.Equal(t, sp.SpanContext.SpanID().String(), all[1]["span_id"], "the line's span")
}

func TestCommandSpanCarriesLineAttributes(t *testing.T) {
	exp := withTracer(t)
	t.Setenv(EnvTraceparent, "")
	log, buf := newLog(t)
	outer := logging.WithAttrs(context.Background(), slog.String("inherited", "yes"))
	ctx, end := Command(outer, log, "index rebuild", []string{"--force"})
	Add(ctx, "index.size", 12)
	Add(ctx, "took", 1500*time.Millisecond)
	Add(ctx, "ids", []int{1, 2})
	Add(ctx, "cfg", struct{ Mode string }{"fast"})
	AddAll(ctx, slog.Group("db", slog.String("name", "main")), slog.Group("", slog.String("inline", "i")), slog.Bool("dry", true))
	end(failure.New(failure.Timeout, "slow", "wait"))

	run := lastLine(t, buf)
	spans := exp.GetSpans()
	require.Len(t, spans, 1)
	sp := spans[0]
	assert.Equal(t, "index rebuild", sp.Name)
	assert.Equal(t, trace.SpanKindInternal, sp.SpanKind)
	assert.False(t, sp.Parent.IsValid(), "want a root span, parent %v", sp.Parent)
	attrs := map[string]string{}
	for _, kv := range sp.Attributes {
		attrs[string(kv.Key)] = kv.Value.String()
	}
	for _, key := range []string{"inherited", "command", "args.flags", "index.size", "took", "ids", "cfg.Mode", "db.name", "inline", "dry", "duration_ms", "exit_code", "outcome", "error.type"} {
		lineVal, ok := run[key]
		if !assert.True(t, ok, "line lacks %s", key) {
			continue
		}
		var lineStr string
		switch v := lineVal.(type) {
		case json.Number:
			lineStr = v.String()
		case bool:
			lineStr = "true"
		default:
			lineStr = v.(string)
		}
		assert.Equal(t, lineStr, attrs[key], "span %s", key)
	}
	assert.NotContains(t, attrs, "exception.type", "the exception event carries it, not a span attribute")
	assert.Equal(t, "Error", sp.Status.Code.String())
	assert.Contains(t, sp.Status.Description, "slow")
	require.Len(t, sp.Events, 1)
	assert.Equal(t, "exception", sp.Events[0].Name)
}

func TestSpanAttrsKeepLargeUnsigned(t *testing.T) {
	got := map[string]string{}
	for _, kv := range spanAttrs([]slog.Attr{slog.Uint64("big", math.MaxUint64), slog.Uint64("small", 7), slog.Uint64("edge", math.MaxInt64)}) {
		got[string(kv.Key)] = kv.Value.String()
	}
	assert.Equal(t, map[string]string{"big": "18446744073709551615", "small": "7", "edge": "9223372036854775807"}, got)
}

func TestOutcomeOf(t *testing.T) {
	for _, tc := range []struct {
		err     error
		outcome string
		level   slog.Level
	}{
		{nil, OutcomeOK, slog.LevelInfo},
		{context.Canceled, OutcomeCancelled, slog.LevelWarn},
		{failure.New(failure.Terminated, "stopped", "rerun"), OutcomeCancelled, slog.LevelWarn},
		{context.DeadlineExceeded, OutcomeError, slog.LevelError},
		{errors.New("x"), OutcomeError, slog.LevelError},
	} {
		o, l := outcomeOf(tc.err)
		assert.Equal(t, tc.outcome, o, "%v", tc.err)
		assert.Equal(t, tc.level, l, "%v", tc.err)
	}
}
