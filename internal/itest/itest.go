// Package itest is the integration lane's TestMain check: a package whose integration tests
// all skipped fails, so a missing dependency cannot pass the lane silently.
package itest

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

type tracker struct {
	mu      sync.Mutex
	marked  int
	skipped []string
	needs   []string
}

var global tracker

// Test marks t as an integration test of the package; call it first in every integration
// test. needs names what the test may skip without ("logcheck on PATH"), for Main's report.
func Test(t testing.TB, needs ...string) { global.test(t, needs) }

// Main runs the package's tests and returns the exit code for os.Exit: 1 when every marked
// test skipped, after naming what they need.
func Main(m interface{ Run() int }) int { return global.result(m.Run(), os.Stderr) }

func (tr *tracker) test(t testing.TB, needs []string) {
	tr.mu.Lock()
	tr.marked++
	tr.mu.Unlock()
	t.Cleanup(func() {
		if !t.Skipped() {
			return
		}
		tr.mu.Lock()
		defer tr.mu.Unlock()
		tr.skipped = append(tr.skipped, t.Name())
		for _, n := range needs {
			if !slices.Contains(tr.needs, n) {
				tr.needs = append(tr.needs, n)
			}
		}
	})
}

func (tr *tracker) result(code int, w io.Writer) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if code != 0 || tr.marked == 0 || len(tr.skipped) < tr.marked {
		return code
	}
	need := ""
	if len(tr.needs) > 0 {
		need = "; they need " + strings.Join(tr.needs, ", ")
	}
	_, _ = fmt.Fprintf(w, "every integration test skipped (%s)%s; go test -tags=integration -v shows each skip's reason\n",
		strings.Join(tr.skipped, ", "), need)
	return 1
}
