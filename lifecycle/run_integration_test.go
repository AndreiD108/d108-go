//go:build integration

package lifecycle_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/contracttest"
	"github.com/AndreiD108/d108-go/internal/itest"
	"github.com/AndreiD108/d108-go/paths"
)

func TestMain(m *testing.M) {
	if name := os.Getenv(envScenario); name != "" {
		runScenario(name)
	}
	os.Exit(itest.Main(m))
}

type line map[string]any

func (l line) str(key string) string {
	s, _ := l[key].(string)
	return s
}

type result struct {
	code    int
	lines   []line
	stderr  string
	elapsed time.Duration
}

// run runs the test binary as the scenario's child, its app directories under a temp dir, and
// reads its log file back. Every line must pass the contract check.
func run(t *testing.T, scenario string, env ...string) result {
	t.Helper()
	itest.Test(t)
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^$"}, scenarios[scenario].args...)...)
	cmd.Env = append(cleanEnv(), paths.TestEnv(childPrefix, dir)...)
	cmd.Env = append(cmd.Env, envScenario+"="+scenario, "LOG_OUTPUT=file")
	cmd.Env = append(cmd.Env, env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	var exit *exec.ExitError
	code := 0
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else {
		require.NoError(t, err, "child stderr: %s", stderr.String())
	}
	return result{code: code, lines: readLines(t, filepath.Join(dir, "logs")), stderr: stderr.String(), elapsed: elapsed}
}

// cleanEnv keeps the environment without the variables that steer the logger or telemetry.
func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasSuffix(key, "LOG_LEVEL") || strings.HasSuffix(key, "LOG_OUTPUT") || strings.HasPrefix(key, "OTEL_") || strings.HasPrefix(key, "D108_LIFECYCLE_") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func readLines(t *testing.T, dir string) []line {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	require.NoError(t, err)
	var lines []line
	var raws [][]byte
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)
		for _, raw := range bytes.Split(bytes.TrimRight(data, "\n"), []byte("\n")) {
			if len(raw) == 0 {
				continue
			}
			raws = append(raws, append(raw, '\n'))
			var l line
			require.NoError(t, json.Unmarshal(raw, &l), "bad line %q", raw)
			lines = append(lines, l)
		}
	}
	t.Run("contract", func(t *testing.T) { contracttest.Check(t, raws) })
	return lines
}

// events returns the event names in order.
func events(lines []line) []string {
	var names []string
	for _, l := range lines {
		if e := l.str("event_name"); e != "" {
			names = append(names, e)
		}
	}
	return names
}

// steps returns the step names of the "step ran" lines in order.
func steps(lines []line) []string {
	var names []string
	for _, l := range lines {
		if l.str("body") == "step ran" {
			names = append(names, l.str("step"))
		}
	}
	return names
}

func last(t *testing.T, lines []line) line {
	t.Helper()
	require.NotEmpty(t, lines)
	return lines[len(lines)-1]
}

func find(lines []line, event string) (line, bool) {
	for _, l := range lines {
		if l.str("event_name") == event {
			return l, true
		}
	}
	return nil, false
}

// assertFields checks the keys in want against l; JSON numbers compare as float64.
func assertFields(t *testing.T, l line, want line) {
	t.Helper()
	got := line{}
	for k := range want {
		if v, ok := l[k]; ok {
			got[k] = v
		}
	}
	assert.Equal(t, want, got, "line %v", l)
}

// silentEndpoint is an OTLP endpoint that accepts connections and never answers, so an export
// to it lasts until its deadline.
func silentEndpoint(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	var conns []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return "http://" + ln.Addr().String()
}
