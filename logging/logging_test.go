package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/identity"
)

var testID = identity.Identity{Name: "golden", Version: "1.0.0", InstanceID: "01JBX7Q2M9K4T8V6W3R5N1P0ZD", PID: 4242}

var fixedNow = time.Date(2026, 10, 27, 14, 3, 11, 482913000, time.UTC)

func clock(t time.Time) func() time.Time { return func() time.Time { return t } }

// capture returns a logger writing JSON lines to the returned buffer.
func capture(t *testing.T, opts ...Option) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	var buf bytes.Buffer
	opts = append([]Option{Writer(&buf), Now(clock(fixedNow))}, opts...)
	return New(testID, opts...), &buf
}

func lines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range bytes.Split(bytes.TrimSuffix(buf.Bytes(), []byte("\n")), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var m map[string]any
		require.NoError(t, dec.Decode(&m), "decode %q", raw)
		out = append(out, m)
	}
	return out
}

func one(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	ls := lines(t, buf)
	require.Len(t, ls, 1, buf.String())
	return ls[0]
}

// assertFields checks each key of want against the decoded line got.
func assertFields(t *testing.T, want, got map[string]any) {
	t.Helper()
	for k, v := range want {
		assert.Equal(t, v, got[k], k)
	}
}

type stackErr struct{ msg string }

func (e stackErr) Error() string      { return e.msg }
func (e stackErr) StackTrace() string { return "main.go:1\nmain.go:2" }

func TestValueConversions(t *testing.T) {
	log, buf := capture(t)
	type point struct {
		X int      `json:"x"`
		Y []string `json:"y"`
	}
	log.Info("v",
		"dur", 1500*time.Millisecond,
		"when", time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600)),
		"nan", math.NaN(),
		"inf", math.Inf(-1),
		"pt", point{X: 1, Y: []string{"a"}},
		"m", map[string]any{"b": 2, "a": nil},
		"bytes", []byte("raw"),
		"u", uint64(7),
		"f", 2.5,
		slog.Group("empty"),
		slog.Group("g", slog.Int("n", 1), slog.Group("h", slog.Bool("ok", true))),
		"event_name", "not.an.event",
		strings.Repeat("k", 129), "dropped",
	)
	got := one(t, buf)
	assertFields(t, map[string]any{
		"dur": "1.5s", "when": "2026-01-02T02:04:05Z", "nan": "NaN", "inf": "-Inf",
		"pt.x": json.Number("1"), "pt.y": `["a"]`, "m.b": json.Number("2"), "bytes": "raw",
		"u": json.Number("7"), "f": json.Number("2.5"), "g.n": json.Number("1"), "g.h.ok": true,
		"attr.event_name": "not.an.event",
	}, got)
	for _, k := range []string{"m.a", "empty", strings.Repeat("k", 129), "event_name"} {
		assert.NotContains(t, got, k, "must not be written")
	}
}

func TestErrorWithStack(t *testing.T) {
	log, buf := capture(t)
	log.Error("x", "err", stackErr{"boom"})
	got := one(t, buf)
	assertFields(t, map[string]any{
		"exception.type": "logging.stackErr", "exception.message": "boom", "exception.stacktrace": "main.go:1\nmain.go:2",
	}, got)
	assert.NotContains(t, got, "err", "the attribute key of an error must not be written")
}

func TestFatalLevel(t *testing.T) {
	log, buf := capture(t)
	log.Log(context.Background(), LevelFatal, "down")
	assertFields(t, map[string]any{"severity_number": json.Number("21"), "severity_text": "FATAL"}, one(t, buf))
}

func TestLoggerAttrsAndGroups(t *testing.T) {
	log, buf := capture(t)
	log.With("svc", "a").WithGroup("db").With("host", "h").Info("q", "ms", 3, logging_eventName())
	assertFields(t, map[string]any{
		"svc": "a", "db.host": "h", "db.ms": json.Number("3"), "event_name": "db.query",
	}, one(t, buf))
}

func logging_eventName() slog.Attr { return Event("db.query") }

func TestContextAttrsPrecedence(t *testing.T) {
	log, buf := capture(t)
	ctx := WithAttrs(context.Background(), slog.String("caller.id", "s7"), slog.Int("x", 1))
	ctx = WithAttrs(ctx, slog.Int("y", 1))
	log.With("x", 0, "z", 0).InfoContext(ctx, "m", "x", 2)
	assertFields(t, map[string]any{
		"caller.id": "s7", "x": json.Number("2"), "y": json.Number("1"), "z": json.Number("0"),
	}, one(t, buf))
	assert.Len(t, Attrs(ctx), 3)
	assert.Same(t, slog.Default(), FromContext(context.Background()), "FromContext without a logger must give slog.Default")
	assert.Same(t, log, FromContext(NewContext(ctx, log)), "FromContext must give the logger NewContext set")
}

func TestLevelFromEnvironment(t *testing.T) {
	_, buf := capture(t)
	t.Setenv("LOG_LEVEL", "warn")
	t.Setenv("GOLDEN_LOG_LEVEL", "debug")
	log := New(testID, Writer(buf), Now(clock(fixedNow)))
	log.Debug("d")
	assert.Len(t, lines(t, buf), 1, "GOLDEN_LOG_LEVEL=debug must win over LOG_LEVEL=warn")
	buf.Reset()
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	log = New(testID, Writer(buf), Now(clock(fixedNow)))
	log.Info("i")
	log.Warn("w")
	ls := lines(t, buf)
	require.Len(t, ls, 1, "LOG_LEVEL=warn must drop info")
	assert.Equal(t, "w", ls[0]["body"])
}

func TestBadSettingsFallBackAndCheckFails(t *testing.T) {
	t.Setenv("LOG_LEVEL", "verbose")
	t.Setenv("LOG_OUTPUT", "")
	err := Check(testID)
	require.True(t, failure.Is(err, failure.Usage), "Check = %v", err)
	require.ErrorContains(t, err, "LOG_LEVEL=verbose")
	var buf bytes.Buffer
	log := New(testID, Writer(&buf), Now(clock(fixedNow)))
	log.Info("still info")
	ls := lines(t, &buf)
	require.Len(t, ls, 2, "want log.fallback then the line at info")
	assert.Equal(t, "log.fallback", ls[0]["event_name"])
	assert.Equal(t, "still info", ls[1]["body"])
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_OUTPUT", "syslog")
	err = Check(testID)
	assert.True(t, failure.Is(err, failure.Usage), "Check = %v", err)
	assert.ErrorContains(t, err, "GOLDEN_LOG_OUTPUT=syslog")
}

// assertOutput checks the resolved output and where it came from.
func assertOutput(t *testing.T, output, source, msg string) {
	t.Helper()
	s := Resolve(testID)
	assert.Equal(t, output, s.Output, msg)
	assert.Equal(t, source, s.OutputSource, msg)
}

func TestOutputSelection(t *testing.T) {
	t.Setenv("JOURNAL_STREAM", "")
	t.Setenv("GOLDEN_LOG_OUTPUT", "")
	t.Setenv("LOG_OUTPUT", "")
	defer func(m []string) { containerMarkers = m }(containerMarkers)
	containerMarkers = nil
	assertOutput(t, OutputFile, "default", "default")
	dir := Resolve(testID).Dir
	assert.True(t, strings.HasSuffix(dir, "/golden/logs") || strings.HasSuffix(dir, "/Logs/golden"), "Dir = %q", dir)

	t.Setenv("LOG_OUTPUT", "stderr")
	assertOutput(t, OutputStderr, "LOG_OUTPUT", "LOG_OUTPUT")
	t.Setenv("GOLDEN_LOG_OUTPUT", "stdout")
	assertOutput(t, OutputStdout, "GOLDEN_LOG_OUTPUT", "GOLDEN_LOG_OUTPUT must win")

	t.Setenv("GOLDEN_LOG_OUTPUT", "")
	t.Setenv("LOG_OUTPUT", "")
	t.Setenv("JOURNAL_STREAM", "1:2")
	assert.False(t, journalMatchesStdout(), "JOURNAL_STREAM=1:2 must not match stdout")
	if dev, ino, ok := stdoutDevIno(); ok {
		t.Setenv("JOURNAL_STREAM", dev+":"+ino)
		assertOutput(t, OutputStdout, "JOURNAL_STREAM matches stdout", "JOURNAL_STREAM matching stdout")
		t.Setenv("LOG_OUTPUT", "file")
		assert.Equal(t, OutputFile, Resolve(testID).Output, "LOG_OUTPUT=file must win over the journal")
	}
}

func TestContainerLogOnlyWhenStdoutIsPID1s(t *testing.T) {
	t.Setenv("JOURNAL_STREAM", "")
	t.Setenv("GOLDEN_LOG_OUTPUT", "")
	t.Setenv("LOG_OUTPUT", "")
	dir := t.TempDir()
	marker, pid1Out, ownOut := dir+"/.containerenv", dir+"/pid1-stdout", dir+"/own-stdout"
	for _, p := range []string{marker, pid1Out, ownOut} {
		require.NoError(t, os.WriteFile(p, nil, 0o600))
	}
	defer func(m []string, l string, out *os.File) {
		containerMarkers, containerLog, os.Stdout = m, l, out
	}(containerMarkers, containerLog, os.Stdout)
	containerMarkers, containerLog = []string{dir + "/.dockerenv", marker}, pid1Out

	stdoutTo := func(path string) {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		require.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })
		os.Stdout = f
	}

	stdoutTo(ownOut)
	assertOutput(t, OutputFile, "default", "a command piped or run by exec in a container must keep stdout for its result")
	stdoutTo(pid1Out)
	assertOutput(t, OutputStdout, "stdout is the container's log", "the container's main process")
	containerMarkers = []string{dir + "/.dockerenv"}
	assert.Equal(t, OutputFile, Resolve(testID).Output, "no marker, no container")
	containerMarkers, containerLog = []string{marker}, dir+"/unreadable"
	assert.Equal(t, OutputFile, Resolve(testID).Output, "PID 1's stdout unreadable")
}

func TestFileOpenFailureFallsBackToStderr(t *testing.T) {
	dir := t.TempDir() + "/not-a-dir"
	require.NoError(t, os.WriteFile(dir, []byte("x"), 0o600))
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	out := captureStderr(t, func() {
		log := New(testID, Dir(dir), Output(OutputFile), Now(clock(fixedNow)))
		log.Info("after", "k", "v")
	})
	ls := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	require.GreaterOrEqual(t, len(ls), 2, "want a text log.fallback line first, got %q", out)
	assert.Contains(t, ls[0], "WARN log.fallback")
	assert.Contains(t, out, "exception.message=mkdir")
	assert.Contains(t, ls[len(ls)-1], "INFO after k=v", "want the line on stderr as text")
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		var b bytes.Buffer
		_, err := b.ReadFrom(r)
		assert.NoError(t, err)
		done <- b.String()
	}()
	fn()
	os.Stderr = old
	require.NoError(t, w.Close())
	return <-done
}

func TestTextRendering(t *testing.T) {
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	oldLocal := time.Local
	time.Local = time.UTC
	defer func() { time.Local = oldLocal }()
	out := captureStderr(t, func() {
		log := New(testID, Output(OutputStderr), Now(clock(fixedNow)))
		ctx := WithAttrs(context.Background(), slog.String("caller.id", "s7"))
		log.InfoContext(ctx, "listening", "addr", ":8080", "note", "has space", "n", 3)
		log.LogAttrs(ctx, slog.LevelWarn, "slow", Event("job.progress"), slog.String("job.name", "reindex"),
			slog.String("detail", strings.Repeat("x", 81)))
		log.Error("sync failed", "err", stackErr{"boom"})
	})
	want := "14:03:11.482 INFO listening caller.id=s7 addr=:8080 note=\"has space\" n=3\n" +
		"14:03:11.482 WARN job.progress body=slow caller.id=s7 job.name=reindex\n" +
		"    detail=" + strings.Repeat("x", 81) + "\n" +
		"14:03:11.482 ERROR sync failed exception.type=logging.stackErr exception.message=boom\n" +
		"    exception.stacktrace=main.go:1\n        main.go:2\n"
	assert.Equal(t, want, out)
}

func stdoutDevIno() (dev, ino string, ok bool) {
	info, err := os.Stdout.Stat()
	if err != nil {
		return "", "", false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", "", false
	}
	return strconv.FormatUint(uint64(st.Dev), 10), strconv.FormatUint(uint64(st.Ino), 10), true
}
