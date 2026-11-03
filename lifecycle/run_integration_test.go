//go:build integration

package lifecycle_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func (l line) num(key string) float64 {
	f, _ := l[key].(float64)
	return f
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
	} else if err != nil {
		t.Fatalf("child: %v; stderr: %s", err, stderr.String())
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
	if err != nil {
		t.Fatal(err)
	}
	var lines []line
	var raws [][]byte
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range bytes.Split(bytes.TrimRight(data, "\n"), []byte("\n")) {
			if len(raw) == 0 {
				continue
			}
			raws = append(raws, append(raw, '\n'))
			var l line
			if err := json.Unmarshal(raw, &l); err != nil {
				t.Fatalf("bad line %q: %v", raw, err)
			}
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
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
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

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
