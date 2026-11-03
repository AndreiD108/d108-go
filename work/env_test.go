package work

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel/trace"
)

func TestEnvWithoutSpanIsNil(t *testing.T) {
	assert.Nil(t, Env(context.Background()))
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
	assert.Equal(t, []string{"TRACEPARENT=00-0102030405060708090a0b0c0d0e0f10-0102030405060708-01", "TRACESTATE=vendor=x"}, Env(ctx))
}
