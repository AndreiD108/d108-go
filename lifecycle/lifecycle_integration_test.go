//go:build integration

package lifecycle_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedactFlagsMasksProcessStartOnly(t *testing.T) {
	r := run(t, "redact")
	require.Equal(t, 0, r.code, "stderr %s", r.stderr)
	start, ok := find(r.lines, "process.start")
	require.True(t, ok, "no process.start")
	args := start.str("process.command_args")
	assert.NotContains(t, args, "pp-secret")
	assert.Contains(t, args, `"--pepper","redacted","--format=json"]`)
}

func TestCleanReturn(t *testing.T) {
	r := run(t, "clean")
	require.Equal(t, 0, r.code, "stderr %s", r.stderr)
	assert.Equal(t, []string{"process.start", "process.stop"}, events(r.lines))
	assert.Equal(t, []string{"c", "b", "a"}, steps(r.lines), "steps must run in reverse order")
	start := r.lines[0]
	assert.NotEmpty(t, start.str("process.executable.path"))
	assert.Equal(t, "go", start.str("process.runtime.name"))
	assert.False(t, strings.HasPrefix(start.str("process.runtime.version"), "go"), "process.runtime.version %q", start.str("process.runtime.version"))
	args := start.str("process.command_args")
	assert.True(t, strings.HasPrefix(args, `["`), "process.command_args %q, want a JSON array string of os.Args", args)
	assert.Contains(t, args, "-test.run=^$")
	assertFields(t, last(t, r.lines), line{"reason": "done", "exit_code": 0.0, "stop_errors": 0.0, "severity_text": "INFO"})
}

func TestSignals(t *testing.T) {
	for _, tc := range []struct {
		sig  string
		code int
	}{{"SIGTERM", 143}, {"SIGINT", 130}, {"SIGHUP", 129}} {
		t.Run(tc.sig, func(t *testing.T) {
			r := run(t, "signal", envSignal+"="+tc.sig)
			require.Equal(t, tc.code, r.code)
			assertFields(t, last(t, r.lines), line{"event_name": "process.stop", "reason": "signal", "signal": tc.sig, "exit_code": float64(tc.code)})
			assert.Equal(t, []string{"a"}, steps(r.lines))
			for _, l := range r.lines {
				assert.NotEqual(t, "ERROR", l.str("severity_text"), "the cancelled return must not be logged: %v", l)
			}
		})
	}
}

func TestStopFromGoroutine(t *testing.T) {
	r := run(t, "stop")
	require.Equal(t, 0, r.code)
	assertFields(t, last(t, r.lines), line{"reason": "app", "exit_code": 0.0})
	var order []string
	for _, l := range r.lines {
		if b := l.str("body"); b == "worker done" || b == "step ran" {
			order = append(order, b)
		}
	}
	assert.Equal(t, []string{"worker done", "step ran"}, order, "the steps must run after the Go goroutines ended")
}

func TestFailingSteps(t *testing.T) {
	r := run(t, "failstep")
	require.Equal(t, 5, r.code, "want not_found")
	assert.Equal(t, []string{"b", "a"}, steps(r.lines), "c panics before it logs")
	var failed []string
	for _, l := range r.lines {
		if l.str("body") == "stop step failed" {
			failed = append(failed, l.str("step"))
			assert.Equal(t, "ERROR", l.str("severity_text"), "step failure line %v", l)
			assert.NotEmpty(t, l.str("exception.message"), "step failure line %v", l)
			if l.str("step") == "c" {
				assert.Equal(t, "work.PanicError", l.str("exception.type"), "panic in a step must be a PanicError")
				assert.NotEmpty(t, l.str("exception.stacktrace"), "panic in a step must have a stack")
			}
		}
	}
	assert.Equal(t, []string{"c", "b"}, failed)
	assertFields(t, last(t, r.lines), line{"reason": "error", "stop_errors": 2.0, "exit_code": 5.0, "error.type": "not_found", "exception.message": "not_found: no index", "severity_text": "ERROR"})
}

func TestHangingStepIsForced(t *testing.T) {
	r := run(t, "hang")
	require.Equal(t, 0, r.code)
	assert.LessOrEqual(t, r.elapsed, 3*time.Second, "grace was 200 ms")
	assertFields(t, last(t, r.lines), line{"event_name": "process.stop", "reason": "forced", "step": "slow", "phase": "steps", "severity_text": "WARN"})
	assert.Empty(t, steps(r.lines), "step a must not run after the forced exit")
}

func TestPanicInGo(t *testing.T) {
	r := run(t, "gopanic")
	require.Equal(t, 1, r.code)
	crash := last(t, r.lines)
	assertFields(t, crash, line{"event_name": "process.crash", "severity_text": "FATAL", "exception.type": "work.PanicError", "exception.message": "panic: boom", "goroutine": "worker", "exit_code": 1.0})
	assert.NotEmpty(t, crash.str("exception.stacktrace"))
	assert.NotContains(t, crash, "reason", "process.crash carries no reason")
	assert.Equal(t, []string{"a"}, steps(r.lines), "the steps must still run")
}

func TestPanicInFunc(t *testing.T) {
	r := run(t, "fnpanic")
	require.Equal(t, 1, r.code)
	crash := last(t, r.lines)
	assertFields(t, crash, line{"event_name": "process.crash", "exception.message": "panic: fn boom"})
	assert.NotContains(t, crash, "goroutine", "a panic in fn names no goroutine")
	assert.Equal(t, []string{"a"}, steps(r.lines))
}

func TestGoroutineError(t *testing.T) {
	r := run(t, "goerror")
	require.Equal(t, 7, r.code, "want remote")
	assertFields(t, last(t, r.lines), line{"reason": "error", "goroutine": "worker", "error.type": "remote", "exception.message": "remote: upstream gone"})
}

func TestSecondSignalForces(t *testing.T) {
	r := run(t, "doublesigint")
	require.Equal(t, 130, r.code)
	assert.LessOrEqual(t, r.elapsed, 3*time.Second, "the second SIGINT must force at once")
	assertFields(t, last(t, r.lines), line{"reason": "forced", "signal": "SIGINT", "step": "slow"})
}

func TestStopLineAfterCap(t *testing.T) {
	r := run(t, "cap")
	require.Equal(t, 0, r.code)
	_, ok := find(r.lines, "log.capped")
	require.True(t, ok, "the cap was not reached; the scenario must write past it")
	assert.Equal(t, "process.stop", last(t, r.lines).str("event_name"))
}

func TestLateErrorIsLoggedNotExitCode(t *testing.T) {
	r := run(t, "lateerror")
	require.Equal(t, 0, r.code, "Stop sets the code, the later error does not")
	var found bool
	for _, l := range r.lines {
		if l.str("body") == "error after the stop started" && l.str("exception.message") == "listener broke" && l.str("severity_text") == "ERROR" {
			found = true
		}
	}
	assert.True(t, found, "the late error must be an ERROR line: %v", r.lines)
	assert.Equal(t, "app", last(t, r.lines).str("reason"))
}

func TestLateOnStopDoesNotRun(t *testing.T) {
	r := run(t, "late-onstop")
	require.Equal(t, 0, r.code)
	assert.Empty(t, steps(r.lines), "a step registered after the stop started ran")
	var warned bool
	for _, l := range r.lines {
		if l.str("severity_text") == "WARN" && l.str("step") == "late" {
			warned = true
		}
	}
	assert.True(t, warned, "no WARN line for the late step")
}

func TestLatePanicIsACrash(t *testing.T) {
	r := run(t, "latepanic")
	require.Equal(t, 1, r.code, "a panic after Stop is still a crash")
	assertFields(t, last(t, r.lines), line{"event_name": "process.crash", "exception.message": "panic: after stop"})
}

func TestGoAfterDrainDoesNotRun(t *testing.T) {
	r := run(t, "lategoroutine")
	require.Equal(t, 0, r.code)
	var warned bool
	for _, l := range r.lines {
		assert.NotEqual(t, "late ran", l.str("body"), "the late goroutine ran")
		if l.str("severity_text") == "WARN" && l.str("goroutine") == "late" {
			warned = true
		}
	}
	assert.True(t, warned, "no WARN line for the late goroutine")
}

func TestForcedLineCountsFailedSteps(t *testing.T) {
	r := run(t, "hangafterfail")
	assertFields(t, last(t, r.lines), line{"reason": "forced", "stop_errors": 1.0, "step": "slow"})
}

func TestForcingSignalSetsTheCode(t *testing.T) {
	r := run(t, "termthenint")
	require.Equal(t, 130, r.code, "the forcing SIGINT wins over the first SIGTERM")
	assertFields(t, last(t, r.lines), line{"reason": "forced", "signal": "SIGTERM", "exit_code": 130.0})
}

func TestFlushIsBounded(t *testing.T) {
	r := run(t, "flush", "OTEL_EXPORTER_OTLP_ENDPOINT="+silentEndpoint(t), "OTEL_SDK_DISABLED=")
	require.Equal(t, 0, r.code, "stderr %s", r.stderr)
	assert.GreaterOrEqual(t, r.elapsed, 1500*time.Millisecond, "the flush bound is 2 s when the grace remainder is below it")
	assert.LessOrEqual(t, r.elapsed, 6*time.Second, "the flush bound is 2 s when the grace remainder is below it")
	assert.Equal(t, "process.stop", last(t, r.lines).str("event_name"), "process.stop must stay the last line")
}

func TestSignalCutsTheFlushAfterADeadlineForce(t *testing.T) {
	r := run(t, "forcedflush", "OTEL_EXPORTER_OTLP_ENDPOINT="+silentEndpoint(t), "OTEL_SDK_DISABLED=")
	require.Equal(t, 130, r.code, "the signal that cut the flush sets the code")
	assert.LessOrEqual(t, r.elapsed, 2500*time.Millisecond, "the SIGINT at 600 ms must cut the 2 s flush (uncut runs take 3 s or more)")
	assertFields(t, last(t, r.lines), line{"reason": "forced", "step": "slow", "exit_code": 0.0})
}

func TestBadEnvRefusesToStart(t *testing.T) {
	r := run(t, "clean", "LOG_LEVEL=loud")
	require.Equal(t, 2, r.code)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.stderr), &envelope), "stderr %q, want the usage envelope", r.stderr)
	assert.Equal(t, "usage", envelope["class"])
	_, ok := find(r.lines, "process.start")
	assert.False(t, ok, "process.start must not be written on a refused start")
}

func TestRunSetsTheDefaultLogger(t *testing.T) {
	r := run(t, "defaultlog")
	require.Equal(t, 0, r.code, "stderr %s", r.stderr)
	require.Len(t, r.lines, 3, "want the default logger's line between process.start and process.stop")
	assertFields(t, r.lines[1], line{"body": "through the default logger", "k": "v", "service.name": "lifecycle-test"})
}
