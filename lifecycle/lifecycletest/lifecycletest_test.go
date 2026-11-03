package lifecycletest_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/lifecycle"
	"github.com/AndreiD108/d108-go/lifecycle/lifecycletest"
)

type line map[string]any

func (l line) str(key string) string {
	s, _ := l[key].(string)
	return s
}

// The runs of the tests below; lifecycletest_integration_test.go checks their lines.
var runs = []func(*testing.T) []lifecycletest.Result{
	func(t *testing.T) []lifecycletest.Result {
		res, _ := runStopOrder(t)
		return []lifecycletest.Result{res}
	},
	func(t *testing.T) []lifecycletest.Result { return []lifecycletest.Result{runRedactFlags(t)} },
	func(t *testing.T) []lifecycletest.Result {
		a, b := runFailingStepAndSecond(t)
		return []lifecycletest.Result{a, b}
	},
	func(t *testing.T) []lifecycletest.Result { return []lifecycletest.Result{runPanicInGo(t)} },
	func(t *testing.T) []lifecycletest.Result { return []lifecycletest.Result{runPanicInFn(t)} },
	func(t *testing.T) []lifecycletest.Result { return []lifecycletest.Result{runGraceForces(t)} },
	func(t *testing.T) []lifecycletest.Result { return []lifecycletest.Result{runConcurrent(t)} },
}

func decode(t *testing.T, res lifecycletest.Result) []line {
	t.Helper()
	var out []line
	for _, raw := range res.Lines {
		var l line
		require.NoError(t, json.Unmarshal(raw, &l), "bad line %q", raw)
		out = append(out, l)
	}
	return out
}

func events(lines []line) []string {
	var names []string
	for _, l := range lines {
		if e := l.str("event_name"); e != "" {
			names = append(names, e)
		}
	}
	return names
}

func bodies(lines []line) []string {
	var out []string
	for _, l := range lines {
		if b := l.str("body"); b != "" {
			out = append(out, b)
		}
	}
	return out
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

func step(ctx context.Context, log *slog.Logger, name string, err error) {
	lifecycle.OnStop(ctx, name, func() error {
		log.InfoContext(ctx, "step "+name)
		return err
	})
}

func runStopOrder(t *testing.T) (lifecycletest.Result, []string) {
	var mu sync.Mutex
	var order []string
	res := lifecycletest.Run(t, func(ctx context.Context, log *slog.Logger) error {
		assert.Same(t, log, slog.Default(), "slog.Default inside fn is not the run's logger")
		step(ctx, log, "store", nil)
		step(ctx, log, "http", nil)
		lifecycle.Go(ctx, "worker", func(ctx context.Context) error {
			<-ctx.Done()
			time.Sleep(20 * time.Millisecond)
			log.InfoContext(ctx, "worker drained")
			return ctx.Err()
		})
		lifecycle.OnStop(ctx, "fn-wait", func() error {
			mu.Lock()
			order = append(order, "fn-wait")
			mu.Unlock()
			return nil
		})
		slog.Info("through the default logger")
		lifecycle.Stop(ctx)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		order = append(order, "fn-returned")
		mu.Unlock()
		return ctx.Err()
	})
	return res, order
}

func TestStopOrder(t *testing.T) {
	prev := slog.Default()
	res, order := runStopOrder(t)
	assert.Same(t, prev, slog.Default(), "the default logger was not restored")
	assert.Equal(t, 0, res.ExitCode)
	assert.Equal(t, lifecycle.ReasonApp, res.Reason)
	assert.Empty(t, res.FailedSteps)
	lines := decode(t, res)
	assert.Equal(t, []string{"process.start", "process.stop"}, events(lines))
	assert.Equal(t, []string{"through the default logger", "worker drained", "step http", "step store"}, bodies(lines), "want the Go drain, then the steps reversed")
	assert.Equal(t, []string{"fn-wait", "fn-returned"}, order, "want the steps before fn returned")
	assertFields(t, lines[len(lines)-1], line{"reason": "app", "service.name": "lifecycletest"})
}

func runRedactFlags(t *testing.T) lifecycletest.Result {
	defer func(args []string) { os.Args = args }(os.Args)
	os.Args = []string{"app", "--pepper=pp-secret"}
	return lifecycletest.Run(t, func(context.Context, *slog.Logger) error { return nil }, lifecycle.RedactFlags("pepper"))
}

func TestRedactFlags(t *testing.T) {
	assert.Equal(t, `["app","--pepper=redacted"]`, decode(t, runRedactFlags(t))[0].str("process.command_args"))
}

func runFailingStepAndSecond(t *testing.T) (lifecycletest.Result, lifecycletest.Result) {
	first := lifecycletest.Run(t, func(ctx context.Context, log *slog.Logger) error {
		step(ctx, log, "a", nil)
		step(ctx, log, "b", errors.New("close failed"))
		lifecycle.OnStop(ctx, "c", func() error { panic("step boom") })
		return failure.New(failure.NotFound, "no index", "run index rebuild")
	})
	second := lifecycletest.Run(t, func(ctx context.Context, log *slog.Logger) error {
		step(ctx, log, "only", nil)
		return nil
	})
	return first, second
}

func TestFailingStepAndSecondRun(t *testing.T) {
	res, second := runFailingStepAndSecond(t)
	assert.Equal(t, failure.Code(failure.NotFound), res.ExitCode)
	assert.Equal(t, lifecycle.ReasonError, res.Reason)
	assert.Equal(t, []string{"c", "b"}, res.FailedSteps)
	lines := decode(t, res)
	assertFields(t, lines[len(lines)-1], line{"event_name": "process.stop", "error.type": "not_found", "stop_errors": 2.0})

	assert.Equal(t, 0, second.ExitCode, "second run")
	assert.Equal(t, lifecycle.ReasonDone, second.Reason, "second run")
	assert.Empty(t, second.FailedSteps, "second run")
	assert.Equal(t, []string{"step only"}, bodies(decode(t, second)), "second run")
}

func runPanicInGo(t *testing.T) lifecycletest.Result {
	return lifecycletest.Run(t, func(ctx context.Context, log *slog.Logger) error {
		step(ctx, log, "a", nil)
		lifecycle.Go(ctx, "worker", func(ctx context.Context) error { panic("boom") })
		<-ctx.Done()
		return ctx.Err()
	})
}

func TestPanicInGo(t *testing.T) {
	res := runPanicInGo(t)
	assert.Equal(t, 1, res.ExitCode)
	assert.Empty(t, res.Reason)
	assert.Empty(t, res.FailedSteps)
	lines := decode(t, res)
	assertFields(t, lines[len(lines)-1], line{"event_name": "process.crash", "goroutine": "worker", "exception.message": "panic: boom"})
	assert.Equal(t, []string{"step a"}, bodies(lines))
}

func runPanicInFn(t *testing.T) lifecycletest.Result {
	return lifecycletest.Run(t, func(ctx context.Context, log *slog.Logger) error {
		panic("fn boom")
	})
}

func TestPanicInFn(t *testing.T) {
	res := runPanicInFn(t)
	assert.Equal(t, 1, res.ExitCode)
	assert.Empty(t, res.Reason)
	lines := decode(t, res)
	assert.Equal(t, "process.crash", lines[len(lines)-1].str("event_name"))
}

func runGraceForces(t *testing.T) lifecycletest.Result {
	return lifecycletest.Run(t, func(ctx context.Context, log *slog.Logger) error {
		lifecycle.OnStop(ctx, "slow", func() error { select {} })
		return nil
	}, lifecycle.Grace(100*time.Millisecond))
}

func TestGraceForcesAHangingStep(t *testing.T) {
	res := runGraceForces(t)
	assert.Equal(t, lifecycle.ReasonForced, res.Reason)
	assert.Equal(t, 0, res.ExitCode)
	lines := decode(t, res)
	assertFields(t, lines[len(lines)-1], line{"reason": "forced", "step": "slow"})
}

// runConcurrent has eight Go goroutines log at once while a step hangs past the grace and
// logs after the harness returned.
func runConcurrent(t *testing.T) lifecycletest.Result {
	released := make(chan struct{})
	res := lifecycletest.Run(t, func(ctx context.Context, log *slog.Logger) error {
		lifecycle.OnStop(ctx, "late", func() error {
			<-released
			log.Info("after the harness returned")
			return nil
		})
		for i := range 8 {
			lifecycle.Go(ctx, "w", func(ctx context.Context) error {
				for range 50 {
					log.InfoContext(ctx, "tick", "worker", i)
				}
				return nil
			})
		}
		lifecycle.Stop(ctx)
		<-ctx.Done()
		return nil
	}, lifecycle.Grace(100*time.Millisecond))
	close(released)
	return res
}

// Lines is whole and stable after a concurrent run and a late writer.
func TestConcurrentLinesAndLateWriter(t *testing.T) {
	res := runConcurrent(t)
	n := len(res.Lines)
	lines := decode(t, res)
	ticks := 0
	for _, l := range lines {
		if l.str("body") == "tick" {
			ticks++
		}
	}
	assert.Equal(t, 400, ticks, "want 400 whole tick lines")
	assert.Equal(t, lifecycle.ReasonForced, res.Reason)
	time.Sleep(20 * time.Millisecond)
	assert.Len(t, res.Lines, n, "Lines changed after Run returned")
}
