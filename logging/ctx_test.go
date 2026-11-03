package logging

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/identity"
)

func TestAttrSetAppearsOnLaterLinesAndNests(t *testing.T) {
	t.Setenv("LOG_LEVEL", "")
	var buf bytes.Buffer
	log := New(identity.New("ctxtest"), Writer(&buf))

	ctx := WithAttrs(context.Background(), slog.String("fixed", "f"), slog.String("k", "fixed"))
	ctx, outer := WithAttrSet(ctx)
	outer.Add(slog.String("outer", "o"), slog.String("k", "outer"))
	inner, set := WithAttrSet(ctx)
	set.Add(slog.String("inner", "i"))

	log.InfoContext(inner, "a", "k", "record")
	set.Add(slog.String("late", "l"))
	log.InfoContext(inner, "b")
	log.InfoContext(ctx, "c")

	got := lines(t, &buf)
	require.Len(t, got, 3)
	a, b, c := got[0], got[1], got[2]
	assertFields(t, map[string]any{"fixed": "f", "outer": "o", "inner": "i", "k": "record"}, a)
	assert.NotContains(t, a, "late", "line a carries an attribute added after it")
	assertFields(t, map[string]any{"late": "l", "k": "outer"}, b)
	assert.NotContains(t, c, "inner", "the outer context sees the inner set")
	assert.Equal(t, "o", c["outer"])
	assert.Nil(t, AttrSetFrom(context.Background()), "AttrSetFrom on a bare context")
	var nilSet *AttrSet
	nilSet.Add(slog.String("x", "y"))
	assert.Nil(t, nilSet.Attrs(), "a nil set has attributes")
}
