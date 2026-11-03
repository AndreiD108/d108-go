package work

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestEnvWithoutSpanIsNil(t *testing.T) {
	if env := Env(context.Background()); env != nil {
		t.Errorf("Env = %v, want nil", env)
	}
}

func TestEnvCarriesTraceparentAndTracestate(t *testing.T) {
	withTracer(t)
	ts, _ := trace.TraceState{}.Insert("vendor", "x")
	parent := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		SpanID:     trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: trace.FlagsSampled,
		TraceState: ts,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), parent)
	env := Env(ctx)
	if len(env) != 2 || env[0] != "TRACEPARENT=00-0102030405060708090a0b0c0d0e0f10-0102030405060708-01" || env[1] != "TRACESTATE=vendor=x" {
		t.Errorf("Env = %v", env)
	}
}
