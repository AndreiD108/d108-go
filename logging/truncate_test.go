package logging

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cutParts(t *testing.T, v any) (head, tail string, n int) {
	t.Helper()
	s, _ := v.(string)
	head, rest, ok := strings.Cut(s, "…[")
	require.True(t, ok, "no sentinel in %.60q", s)
	count, tail, ok := strings.Cut(rest, " bytes cut]…")
	require.True(t, ok, "malformed sentinel in %.60q", rest)
	n, err := strconv.Atoi(count)
	require.NoError(t, err, "count %q", count)
	return head, tail, n
}

func TestTruncateCutsLongestFirstAndFits(t *testing.T) {
	log, buf := capture(t)
	big := strings.Repeat("b", 70000)
	mid := strings.Repeat("m", 1000)
	log.Info("dump", "mid", mid, "big", big)
	assert.LessOrEqual(t, buf.Len(), MaxLineBytes, "line length")
	got := one(t, buf)
	assert.Equal(t, mid, got["mid"], "the shorter value must stay whole")
	head, tail, n := cutParts(t, got["big"])
	assert.True(t, strings.HasPrefix(big, head), "head is not the value's start")
	assert.True(t, strings.HasSuffix(big, tail), "tail is not the value's end")
	assert.Equal(t, len(big)-len(head)-len(tail), n, "bytes cut")
	assert.InDelta(t, len(head), len(tail), 1, "halves differ")
	assert.Equal(t, true, got["log.truncated"])
}

func TestTruncateBodyAndTies(t *testing.T) {
	log, buf := capture(t)
	a := strings.Repeat("a", 40000)
	b := strings.Repeat("b", 40000)
	log.Info(a, "second", b)
	assert.LessOrEqual(t, buf.Len(), MaxLineBytes, "line length")
	got := one(t, buf)
	second, ok := got["second"].(string)
	assert.True(t, ok, "second is not a string")
	assert.NotContains(t, second, "…[", "on a tie the key written first (body) is cut, not the later one")
	head, _, _ := cutParts(t, got["body"])
	assert.True(t, strings.HasPrefix(a, head), "body was not cut from its own content")
}

func TestTruncateEachValueOnceAndFloor(t *testing.T) {
	log, buf := capture(t)
	attrs := []any{}
	for i := 0; i < 300; i++ {
		attrs = append(attrs, "k"+string(rune('a'+i%26))+string(rune('a'+i/26)), strings.Repeat("v", 300))
	}
	log.Info("many", attrs...)
	got := one(t, buf)
	cuts := 0
	for k, v := range got {
		s, ok := v.(string)
		if !ok || !strings.Contains(s, "…[") {
			continue
		}
		cuts++
		assert.GreaterOrEqual(t, len(s), MinKeptBytes, "%s kept too little", k)
		assert.Equal(t, 1, strings.Count(s, "…["), "%s was cut more than once", k)
	}
	assert.NotZero(t, cuts, "no value was cut")
	assert.Equal(t, true, got["log.truncated"])
}

func TestTruncateKeepsUTF8Boundaries(t *testing.T) {
	log, buf := capture(t)
	s := strings.Repeat("é", 40000)
	log.Info("utf8", "s", s)
	require.True(t, utf8.Valid(buf.Bytes()), "line is not valid UTF-8")
	head, tail, n := cutParts(t, one(t, buf)["s"])
	assert.True(t, utf8.ValidString(head), "cut fell inside a character")
	assert.True(t, utf8.ValidString(tail), "cut fell inside a character")
	assert.Equal(t, 0, n%2, "cut fell inside a character: n %d", n)
}

func TestLineThatCannotFitIsWrittenAsIs(t *testing.T) {
	log, buf := capture(t)
	var attrs []slog.Attr
	for i := 0; i < 400; i++ {
		attrs = append(attrs, slog.String("key_"+strings.Repeat("x", 10)+"_"+string(rune('a'+i%26))+string(rune('a'+i/26)), strings.Repeat("v", 200)))
	}
	log.LogAttrs(context.Background(), slog.LevelInfo, "wide", attrs...)
	require.Greater(t, buf.Len(), MaxLineBytes, "test needs a line over the limit")
	got := one(t, buf)
	assert.NotContains(t, got, "log.truncated", "nothing was cut")
	assert.Len(t, got, 400+8, "keys were removed")
}

func TestTruncateSentinelDigitsCountAgainstTheLimit(t *testing.T) {
	// The sentinel's digit count grows with the bytes removed; the 8-process test once produced
	// a 65537-byte line this way. Try excesses around each power of ten.
	for _, extra := range []int{1, 9, 10, 99, 100, 999, 1000, 9979, 9980, 9981, 9999, 10000, 99979, 99980, 99999, 100000} {
		log, buf := capture(t)
		log.Info("edge", "pad", strings.Repeat("p", MaxLineBytes+extra))
		assert.LessOrEqual(t, buf.Len(), MaxLineBytes, "extra %d", extra)
		head, tail, n := cutParts(t, one(t, buf)["pad"])
		assert.Equal(t, MaxLineBytes+extra-len(head)-len(tail), n, "extra %d", extra)
	}
}
