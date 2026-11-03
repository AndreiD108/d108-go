package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fileLogger returns a logger writing dated files in a temp dir with a settable clock.
func fileLogger(t *testing.T, now *time.Time, opts ...Option) (*slog.Logger, string) {
	t.Helper()
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	dir := t.TempDir()
	opts = append([]Option{Output(OutputFile), Dir(dir), Now(func() time.Time { return *now })}, opts...)
	return New(testID, opts...), dir
}

func readLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return lines(t, bytes.NewBuffer(raw))
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Size()
}

func TestDateRolloverAndModes(t *testing.T) {
	now := time.Date(2026, 10, 27, 23, 59, 59, 0, time.UTC)
	log, dir := fileLogger(t, &now)
	log.Info("before")
	now = now.Add(2 * time.Second)
	log.Info("after")
	day1 := readLines(t, filepath.Join(dir, "golden.2026-10-27.jsonl"))
	day2 := readLines(t, filepath.Join(dir, "golden.2026-10-28.jsonl"))
	require.Len(t, day1, 1, "day 1")
	require.Len(t, day2, 1, "day 2")
	assert.Equal(t, "before", day1[0]["body"])
	assert.Equal(t, "after", day2[0]["body"])
	info, err := os.Stat(filepath.Join(dir, "golden.2026-10-28.jsonl"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "file mode")
	sub := filepath.Join(dir, "sub")
	New(testID, Output(OutputFile), Dir(sub), Now(func() time.Time { return now })).Info("x")
	dirInfo, err := os.Stat(sub)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm(), "dir mode")
}

func TestSizeCap(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	log, dir := fileLogger(t, &now, MaxFileBytes(10000))
	path := filepath.Join(dir, "golden.2026-10-27.jsonl")
	for i := 0; i < 100; i++ {
		log.Info("fill", "i", i)
	}
	ls := readLines(t, path)
	capped := 0
	for _, l := range ls {
		if l["event_name"] == "log.capped" {
			capped++
			assert.Contains(t, l, "size_bytes", "log.capped without size_bytes")
		}
	}
	require.Equal(t, 1, capped, "log.capped lines")
	assert.Equal(t, "log.capped", ls[len(ls)-1]["event_name"], "after the cap an info line got through")

	log.Error("still written")
	log.LogAttrs(context.Background(), slog.LevelInfo, "", Event("process.stop"))
	log.Info("not written")
	ls = readLines(t, path)
	n := len(ls)
	assert.Equal(t, "still written", ls[n-2]["body"], "ERROR must pass after the cap")
	assert.Equal(t, "process.stop", ls[n-1]["event_name"], "process.* must pass after the cap")
	for i := 0; i < 40; i++ {
		log.Error("flood", "pad", strings.Repeat("x", 100))
	}
	before := fileSize(t, path)
	assert.LessOrEqual(t, before, int64(10000+1000+300), "errors kept going past the further 10 %")
	log.Error("over")
	assert.Equal(t, before, fileSize(t, path), "a line was written past the further 10 %")

	now = now.Add(24 * time.Hour)
	log.Info("new day")
	next := readLines(t, filepath.Join(dir, "golden.2026-10-28.jsonl"))
	require.Len(t, next, 1, "the cap must reset on the next day")
	assert.Equal(t, "new day", next[0]["body"])
}

func TestDroppedCount(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	var got []byte
	s, err := openFileSink(dir, "golden", 0, 14, func() time.Time { return now }, func(level slog.Level, event string, attrs ...slog.Attr) []byte {
		b, _ := json.Marshal(map[string]any{"event_name": event, "count": attrs[0].Value.Int64()})
		got = append(b, '\n')
		return got
	})
	require.NoError(t, err)
	require.NoError(t, s.f.Close())
	s.write([]byte("lost 1\n"), meta{})
	s.write([]byte("lost 2\n"), meta{})
	require.Equal(t, 2, s.dropped)
	now = now.Add(24 * time.Hour)
	s.write([]byte("{\"body\":\"ok\"}\n"), meta{})
	raw, _ := os.ReadFile(filepath.Join(dir, "golden.2026-10-28.jsonl"))
	want := `{"count":2,"event_name":"log.dropped"}` + "\n" + `{"body":"ok"}` + "\n"
	assert.Equal(t, want, string(raw), "want log.dropped count 2 then the line")
	assert.Equal(t, 0, s.dropped, "after a successful write")
}

func TestRetention(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	for _, name := range []string{"golden.2026-10-01.jsonl", "golden.2026-10-12.jsonl", "golden.2026-10-13.jsonl", "other.2026-10-01.jsonl", "golden.notes.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600))
	}
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	New(testID, Output(OutputFile), Dir(dir), Now(func() time.Time { return now }), KeepDays(14))
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.Equal(t, []string{"golden.2026-10-13.jsonl", "golden.2026-10-27.jsonl", "golden.notes.txt", "other.2026-10-01.jsonl"}, names, "after retention")
}

func TestConcurrentGoroutines(t *testing.T) {
	writeGoroutines(t)
}

// writeGoroutines has 8 goroutines write 300 lines each to one file and returns its lines.
func writeGoroutines(t *testing.T) [][]byte {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	log, dir := fileLogger(t, &now, MaxFileBytes(0))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			r := rand.New(rand.NewSource(int64(g)))
			for i := 0; i < 300; i++ {
				log.Info("line", "g", g, "i", i, "pad", strings.Repeat("p", payloadSize(r)))
			}
		}(g)
	}
	wg.Wait()
	return fileLines(t, filepath.Join(dir, "golden.2026-10-27.jsonl"), 8*300)
}

// payloadSize is mostly small, one in four up to 70 KB, as the 2026-10-26 experiment.
func payloadSize(r *rand.Rand) int {
	if r.Intn(4) == 0 {
		return r.Intn(70000)
	}
	return r.Intn(1000)
}

// fileLines reads the lines of path and checks their count.
func fileLines(t *testing.T, path string, want int) [][]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var lines [][]byte
	for _, l := range bytes.SplitAfter(raw, []byte("\n")) {
		if len(l) > 0 {
			lines = append(lines, l)
		}
	}
	assert.Len(t, lines, want)
	return lines
}

func TestCapHoldsAcrossReopen(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "golden.2026-10-27.jsonl")
	open := func() *slog.Logger {
		return New(testID, Output(OutputFile), Dir(dir), Now(func() time.Time { return now }), MaxFileBytes(10000))
	}
	log := open()
	for i := 0; i < 200; i++ {
		log.Error("flood", "pad", strings.Repeat("x", 100))
	}
	size := fileSize(t, path)
	require.GreaterOrEqual(t, size, int64(10000), "test needs an exhausted file")
	require.LessOrEqual(t, size, int64(11000+300), "test needs an exhausted file")
	for i := 0; i < 5; i++ {
		log = open()
		log.Error("after restart")
		log.LogAttrs(context.Background(), slog.LevelInfo, "", Event("process.start"))
	}
	assert.Equal(t, size, fileSize(t, path), "an exhausted file grew on reopen")
}

func TestPartialWriteGetsNewlineAndCount(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	s, err := openFileSink(dir, "golden", 0, 0, func() time.Time { return now }, func(level slog.Level, event string, attrs ...slog.Attr) []byte {
		return []byte(`{"event_name":"` + event + `","count":` + strconv.FormatInt(attrs[0].Value.Int64(), 10) + "}\n")
	})
	require.NoError(t, err)
	path := filepath.Join(dir, "golden.2026-10-27.jsonl")
	s.raw([]byte(`{"body":"first"}` + "\n"))
	// Simulate the short write: write a cut line directly, then account for it as raw does.
	_, err = s.f.Write([]byte(`{"body":"cu` + "\n"))
	require.NoError(t, err)
	s.dropped++
	s.write([]byte(`{"body":"third"}`+"\n"), meta{})
	raw, _ := os.ReadFile(path)
	want := `{"body":"first"}` + "\n" + `{"body":"cu` + "\n" + `{"event_name":"log.dropped","count":1}` + "\n" + `{"body":"third"}` + "\n"
	assert.Equal(t, want, string(raw))
}

func TestRetentionRunsDaily(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	for _, name := range []string{"golden.2026-10-13.jsonl", "other.2026-10-01.jsonl"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o600))
	}
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("GOLDEN_LOG_LEVEL", "")
	expired := filepath.Join(dir, "golden.2026-10-13.jsonl")
	log := New(testID, Output(OutputFile), Dir(dir), Now(func() time.Time { return now }), KeepDays(14))
	log.Info("day 1")
	require.FileExists(t, expired, "a file exactly KeepDays old must stay")
	now = now.Add(23 * time.Hour)
	log.Info("still day 1 sweep")
	require.FileExists(t, expired, "the sweep must not run before 24 h")
	now = now.Add(2 * time.Hour)
	log.Info("day 2")
	assert.NoFileExists(t, expired, "the daily sweep must remove the expired file")
	assert.FileExists(t, filepath.Join(dir, "other.2026-10-01.jsonl"), "another service's file must stay")
}
