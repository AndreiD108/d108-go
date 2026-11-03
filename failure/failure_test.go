package failure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedTable(t *testing.T) {
	want := map[Class]int{
		OK: 0, Internal: 1, Usage: 2, Auth: 3, Permission: 4, NotFound: 5, Conflict: 6,
		Remote: 7, Timeout: 8, Cancelled: 130, Terminated: 143,
	}
	for class, code := range want {
		assert.Equal(t, code, Code(class), "Code(%q)", class)
	}
	assert.Equal(t, 1, Code("unknown"))
}

func TestClassOf(t *testing.T) {
	cases := []struct {
		err  error
		want Class
		code int
	}{
		{nil, OK, 0},
		{New(NotFound, "no such channel", "list channels"), NotFound, 5},
		{fmt.Errorf("wrapped: %w", New(Auth, "token rejected", "run login")), Auth, 3},
		{context.Canceled, Cancelled, 130},
		{fmt.Errorf("op: %w", context.DeadlineExceeded), Timeout, 8},
		{errors.New("plain"), Internal, 1},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, ClassOf(c.err), "ClassOf(%v)", c.err)
		assert.Equal(t, c.code, ExitCode(c.err), "ExitCode(%v)", c.err)
		assert.True(t, Is(c.err, c.want), "Is(%v, %q)", c.err, c.want)
	}
}

func TestWrapKeepsCause(t *testing.T) {
	cause := errors.New("dial tcp: i/o timeout")
	err := Wrap(cause, Remote, "the server did not answer", "retry in a minute", "attempt", 3)
	require.ErrorIs(t, err, cause)
	require.EqualError(t, err, "remote: the server did not answer")
	assert.Equal(t, 3, From(err).Details["attempt"])
}

func TestNewPanicsOnEmptyNextStep(t *testing.T) {
	assert.Panics(t, func() { _ = New(Usage, "bad flag", "") })
}

func TestRegister(t *testing.T) {
	Register("quota", 9)
	assert.Equal(t, 9, Code("quota"))
	for _, c := range []struct {
		class Class
		code  int
	}{{"low", 8}, {"high", 126}, {"quota", 10}, {"again", 9}} {
		assert.Panics(t, func() { Register(c.class, c.code) }, "Register(%q, %d)", c.class, c.code)
	}
}

func TestWriteEnvelope(t *testing.T) {
	var buf bytes.Buffer
	err := New(Usage, "unknown format", "use one of json, text", "format", "xml")
	require.NoError(t, Write(&buf, err))
	line := buf.String()
	assert.Equal(t, 1, strings.Count(line, "\n"), "envelope is not one line: %q", line)
	assert.True(t, strings.HasSuffix(line, "\n"), "envelope is not one line: %q", line)
	var got map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "usage", got["class"])
	assert.Equal(t, "unknown format", got["message"])
	assert.Equal(t, "use one of json, text", got["next_step"])
	details, _ := got["details"].(map[string]any)
	assert.Equal(t, "xml", details["format"])

	buf.Reset()
	require.NoError(t, Write(&buf, New(Internal, "x", "y", "bad", func() {})))
	assert.NotContains(t, buf.String(), "details", "unencodable details were not dropped")

	buf.Reset()
	require.NoError(t, Write(&buf, errors.New("boom")))
	assert.Contains(t, buf.String(), `"class":"internal"`)
	assert.Contains(t, buf.String(), `"cause":"boom"`)
}
