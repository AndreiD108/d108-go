// Package golden runs every case of the contract's corpus through logging and compares the
// written line with the expected object; the integration lane checks the lines with logcheck.
package golden

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/logging"
)

type corpus struct {
	Context struct {
		Name       string `json:"service.name"`
		Version    string `json:"service.version"`
		InstanceID string `json:"service.instance.id"`
		Now        string `json:"now"`
		MinLevel   string `json:"min_level"`
		PID        int    `json:"process.pid"`
	} `json:"context"`
	Cases []struct {
		Name     string          `json:"name"`
		Call     call            `json:"call"`
		Expected json.RawMessage `json:"expected"`
		Checks   []string        `json:"checks"`
	} `json:"cases"`
}

type call struct {
	Level string            `json:"level"`
	Msg   string            `json:"msg"`
	Event *string           `json:"event"`
	Attrs []json.RawMessage `json:"attrs"`
	Error *errorSpec        `json:"error"`
	Span  *struct {
		TraceID string `json:"trace_id"`
		SpanID  string `json:"span_id"`
	} `json:"span"`
	Run map[string]any `json:"run"`
}

type errorSpec struct {
	Type    string  `json:"type"`
	Message string  `json:"message"`
	Stack   *string `json:"stack"`
}

func load(t *testing.T) corpus {
	t.Helper()
	raw, err := os.ReadFile("cases.json")
	require.NoError(t, err)
	var c corpus
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	require.NoError(t, dec.Decode(&c))
	return c
}

// writer sets the corpus's level variables and returns its logger over buf at the corpus's
// clock.
func writer(t *testing.T, c corpus) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	t.Setenv("LOG_LEVEL", c.Context.MinLevel)
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	now, err := time.Parse(time.RFC3339Nano, c.Context.Now)
	require.NoError(t, err)
	id := identity.Identity{Name: c.Context.Name, Version: c.Context.Version, InstanceID: c.Context.InstanceID, PID: c.Context.PID}
	var buf bytes.Buffer
	return logging.New(id, logging.Writer(&buf), logging.Now(func() time.Time { return now })), &buf
}

// write runs one case's call through log and returns what it wrote to buf.
func write(t *testing.T, log *slog.Logger, buf *bytes.Buffer, c call) []byte {
	t.Helper()
	buf.Reset()
	ctx := context.Background()
	if c.Run != nil {
		runCase(ctx, log, c.Run)
	} else {
		ctx = spanContext(t, ctx, c)
		level := parseLevel(t, c.Level)
		attrs := attrsOf(t, c.Attrs)
		if c.Event != nil {
			attrs = append([]slog.Attr{logging.Event(*c.Event)}, attrs...)
		}
		if c.Error != nil {
			attrs = append(attrs, slog.Any("error", errorOf(t, c.Error)))
		}
		log.LogAttrs(ctx, level, c.Msg, attrs...)
	}
	return append([]byte(nil), buf.Bytes()...)
}

func TestCorpus(t *testing.T) {
	c := load(t)
	log, buf := writer(t, c)
	require.Len(t, c.Cases, 16)
	for _, tc := range c.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			line := write(t, log, buf, tc.Call)

			if string(tc.Expected) == "null" {
				require.Empty(t, line, "expected nothing")
				return
			}
			require.NotEmpty(t, line, "nothing was written")
			assert.True(t, bytes.HasPrefix(line, []byte(`{"timestamp":`)), "timestamp is not the first key: %.60s", line)
			assert.Equal(t, 1, bytes.Count(line, []byte("\n")), "the output must be one line: %q", line)
			assert.True(t, bytes.HasSuffix(line, []byte("\n")), "the output must end in a newline: %q", line)
			got := decode(t, line)
			if string(tc.Expected) == `"see checks"` {
				checkOversized(t, line, got, tc.Call)
				return
			}
			assert.Equal(t, decode(t, tc.Expected), got)
		})
	}
}

func decode(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	require.NoError(t, dec.Decode(&m), "decode %q", raw)
	return m
}

func parseLevel(t *testing.T, s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	case "fatal":
		return logging.LevelFatal
	}
	require.FailNow(t, "unknown level", s)
	return 0
}

func spanContext(t *testing.T, ctx context.Context, c call) context.Context {
	if c.Span == nil {
		return ctx
	}
	traceID, err := trace.TraceIDFromHex(c.Span.TraceID)
	require.NoError(t, err)
	spanID, err := trace.SpanIDFromHex(c.Span.SpanID)
	require.NoError(t, err)
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
	return trace.ContextWithSpanContext(ctx, sc)
}

// attrsOf turns the corpus's [key, value] pairs into slog attributes: an object is a group,
// {"repeat", "count"} a repeated string, an array and null are passed as Any.
func attrsOf(t *testing.T, pairs []json.RawMessage) []slog.Attr {
	var attrs []slog.Attr
	for _, p := range pairs {
		var pair []json.RawMessage
		require.NoError(t, json.Unmarshal(p, &pair), "bad attr pair %s", p)
		require.Len(t, pair, 2, "bad attr pair %s", p)
		var key string
		require.NoError(t, json.Unmarshal(pair[0], &key))
		attrs = append(attrs, attrOf(t, key, pair[1]))
	}
	return attrs
}

func attrOf(t *testing.T, key string, raw json.RawMessage) slog.Attr {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	require.NoError(t, dec.Decode(&v))
	return attrValue(t, key, v)
}

func attrValue(t *testing.T, key string, v any) slog.Attr {
	switch x := v.(type) {
	case map[string]any:
		if s, ok := x["repeat"].(string); ok && len(x) == 2 {
			n, _ := x["count"].(json.Number).Int64()
			return slog.String(key, strings.Repeat(s, int(n)))
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		// The corpus lists group members in a fixed order; a map loses it, so sort by the
		// order they appear in the expected flattening (size before ok).
		sortGroupKeys(keys)
		members := make([]any, 0, len(keys))
		for _, k := range keys {
			members = append(members, attrValue(t, k, x[k]))
		}
		return slog.Group(key, members...)
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return slog.Int64(key, i)
		}
		f, _ := x.Float64()
		return slog.Float64(key, f)
	case string:
		return slog.String(key, x)
	case bool:
		return slog.Bool(key, x)
	default:
		return slog.Any(key, v)
	}
}

func sortGroupKeys(keys []string) {
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
}

// errorOf makes a Go error whose type name and message match the corpus.
func errorOf(t *testing.T, spec *errorSpec) error {
	var err error
	switch spec.Type {
	case "net.OpError":
		err = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("i/o timeout")}
	default:
		require.FailNow(t, "the corpus uses an error type this test does not make", spec.Type)
	}
	require.EqualError(t, err, spec.Message)
	return err
}

// runCase writes the wide event the way the work package ends a unit of work.
func runCase(ctx context.Context, log *slog.Logger, run map[string]any) {
	var attrs []slog.Attr
	outcome := "ok"
	var errSpec *errorSpec
	if e, ok := run["error"].(map[string]any); ok {
		outcome = "error"
		errSpec = &errorSpec{Type: e["type"].(string), Message: e["message"].(string)}
	}
	switch run["kind"] {
	case "command":
		flags := run["flags"].([]any)
		parts := make([]string, len(flags))
		for i, f := range flags {
			parts[i] = f.(string)
		}
		attrs = append(attrs, logging.Event("command.run"),
			slog.String("command", run["command"].(string)),
			slog.String("args.flags", strings.Join(parts, " ")),
			number("duration_ms", run["duration_ms"]),
			number("exit_code", run["exit_code"]),
			slog.String("outcome", outcome))
	case "request":
		attrs = append(attrs, logging.Event("request.handled"),
			slog.String("http.request.method", run["http.request.method"].(string)),
			slog.String("http.route", run["http.route"].(string)),
			number("http.response.status_code", run["http.response.status_code"]),
			number("duration_ms", run["duration_ms"]),
			slog.String("outcome", outcome),
			slog.String("caller.id", run["caller.id"].(string)))
	}
	level := slog.LevelInfo
	if errSpec != nil {
		level = slog.LevelError
		err := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("i/o timeout")}
		attrs = append(attrs, slog.String("error.type", string(failure.ClassOf(err))), slog.Any("error", err))
	}
	log.LogAttrs(ctx, level, "", attrs...)
}

func number(key string, v any) slog.Attr {
	i, _ := v.(json.Number).Int64()
	return slog.Int64(key, i)
}

func checkOversized(t *testing.T, line []byte, got map[string]any, c call) {
	assert.LessOrEqual(t, len(line), 64<<10, "line size")
	assert.Equal(t, "keep", got["small"])
	assert.Equal(t, true, got["log.truncated"])
	for _, k := range []string{"timestamp", "severity_number", "severity_text", "body", "service.name", "service.version", "service.instance.id", "process.pid"} {
		assert.Contains(t, got, k, "fixed key missing")
	}
	assert.Equal(t, c.Msg, got["body"])
	payload, _ := got["payload"].(string)
	input := strings.Repeat("a", 100000)
	head, rest, ok := strings.Cut(payload, "…[")
	require.True(t, ok, "payload has no sentinel: %.80s", payload)
	count, tail, ok := strings.Cut(rest, " bytes cut]…")
	require.True(t, ok, "payload sentinel is malformed: %.80s", rest)
	assert.True(t, strings.HasPrefix(input, head), "head is not a prefix of the input")
	assert.True(t, strings.HasSuffix(input, tail), "tail is not a suffix of the input")
	n, err := json.Number(count).Int64()
	require.NoError(t, err, "count %q is not a number", count)
	assert.Equal(t, int64(len(input)-len(head)-len(tail)), n, "N")
	assert.GreaterOrEqual(t, len(payload), 256, "payload kept too few bytes")
}
