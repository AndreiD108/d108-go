package work

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/logging"
)

func TestRequestHandledOK(t *testing.T) {
	log, buf := newLog(t)
	ctx, end := Request(context.Background(), log, "get-plot", Caller("sess-1"))
	Add(ctx, "myapp.code", "not_found")
	log.InfoContext(ctx, "looking")
	end(nil)

	all := lines(t, buf)
	require.Len(t, all, 2, buf.String())
	want(t, all[0], "body", "looking")
	want(t, all[0], "rpc.method", "get-plot")
	want(t, all[0], "caller.id", "sess-1")
	absent(t, all[0], "trace_id", "span_id")

	run := all[1]
	want(t, run, "event_name", "request.handled")
	want(t, run, "severity_text", "INFO")
	want(t, run, "rpc.method", "get-plot")
	want(t, run, "caller.id", "sess-1")
	want(t, run, "outcome", "ok")
	want(t, run, "myapp.code", "not_found")
	assert.IsType(t, json.Number(""), run["duration_ms"], "duration_ms")
	absent(t, run, "exit_code", "error.type", "exception.type", "exception.message", "http.request.method")
}

func TestRequestHandledError(t *testing.T) {
	log, buf := newLog(t)
	_, end := Request(context.Background(), log, "render")
	end(failure.New(failure.Remote, "renderer said no", "retry"))
	run := lastLine(t, buf)
	want(t, run, "severity_text", "ERROR")
	want(t, run, "outcome", "error")
	want(t, run, "error.type", "remote")
	want(t, run, "exception.type", "failure.Error")
	want(t, run, "exception.message", "remote: renderer said no")
	absent(t, run, "caller.id", "exit_code")

	_, end = Request(context.Background(), log, "render")
	end(errors.New("boom"))
	run = lastLine(t, buf)
	want(t, run, "error.type", "internal")
	want(t, run, "exception.message", "boom")
}

func TestRequestHandledCancelled(t *testing.T) {
	log, buf := newLog(t)
	_, end := Request(context.Background(), log, "stream")
	end(failure.Wrap(context.Canceled, failure.Cancelled, "stream cut by the stop", "rerun"))
	run := lastLine(t, buf)
	want(t, run, "severity_text", "WARN")
	want(t, run, "outcome", "cancelled")
	want(t, run, "error.type", "cancelled")
	absent(t, run, "exception.type", "exception.message")
}

func TestRequestEndOnceAndNilLog(t *testing.T) {
	log, buf := newLog(t)
	ctx := logging.NewContext(context.Background(), log)
	_, end := Request(ctx, nil, "x")
	end(nil)
	end(errors.New("again"))
	assert.Len(t, lines(t, buf), 1)
}

func TestRequestContinuesTraceparent(t *testing.T) {
	exp := withTracer(t)
	log, buf := newLog(t)
	const parent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	ctx, end := Request(context.Background(), log, "get-plot", Traceparent(parent))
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
	assert.Equal(t, "get-plot", sp.Name)
	assert.Equal(t, trace.SpanKindServer, sp.SpanKind)
	assert.Equal(t, "b7ad6b7169203331", sp.Parent.SpanID().String(), "parent")
	assert.True(t, sp.Parent.IsRemote(), "parent is not remote")
	assert.Equal(t, sp.SpanContext.SpanID().String(), all[1]["span_id"], "the line's span")
}

// A request without a usable traceparent is a root even inside the server's own span: the
// server's ctx keeps its values but does not parent the request.
func TestRequestBadTraceparentIsRoot(t *testing.T) {
	exp := withTracer(t)
	log, buf := newLog(t)
	type key struct{}
	serverCtx, serverSpan := otel.Tracer(tracerName).Start(context.WithValue(context.Background(), key{}, "kept"), "server")
	defer serverSpan.End()
	for _, tp := range []string{"", "garbage", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331"} {
		ctx, end := Request(serverCtx, log, "get-plot", Traceparent(tp), Caller("c"))
		assert.Equal(t, "kept", ctx.Value(key{}), "the request ctx lost the server ctx's values")
		Add(ctx, "k", 1)
		end(failure.New(failure.Timeout, "slow", "wait"))
	}
	spans := exp.GetSpans()
	require.Len(t, spans, 3)
	for _, sp := range spans {
		assert.False(t, sp.Parent.IsValid(), "want a root span, parent %v", sp.Parent)
		assert.NotEqual(t, serverSpan.SpanContext().TraceID(), sp.SpanContext.TraceID(), "want a root span in its own trace")
		attrs := map[string]string{}
		for _, kv := range sp.Attributes {
			attrs[string(kv.Key)] = kv.Value.String()
		}
		for k, v := range map[string]string{"rpc.method": "get-plot", "caller.id": "c", "k": "1", "outcome": "error", "error.type": "timeout"} {
			assert.Equal(t, v, attrs[k], k)
		}
		assert.NotEmpty(t, attrs["duration_ms"])
		assert.NotContains(t, attrs, "exception.type", "the exception event carries it, not a span attribute")
		assert.Equal(t, "Error", sp.Status.Code.String())
		if assert.Len(t, sp.Events, 1) {
			assert.Equal(t, "exception", sp.Events[0].Name)
		}
	}
	run := lastLine(t, buf)
	want(t, run, "trace_id", spans[2].SpanContext.TraceID().String())
	absent(t, run, "traceparent")
}
