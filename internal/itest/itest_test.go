package itest

import (
	"fmt"
	"strings"
	"testing"
)

// fake is a finished test: Cleanup runs at once with the outcome set.
type fake struct {
	testing.TB
	name    string
	skipped bool
}

func (f fake) Name() string      { return f.name }
func (f fake) Skipped() bool     { return f.skipped }
func (f fake) Cleanup(fn func()) { fn() }

// run marks one test per outcome on a fresh tracker; true skips.
func run(outcomes ...bool) *tracker {
	tr := &tracker{}
	for i, skip := range outcomes {
		tr.test(fake{name: fmt.Sprintf("T%d", i), skipped: skip}, []string{"logcheck on PATH", []string{"a", "b"}[i%2]})
	}
	return tr
}

func TestEverySkippedFails(t *testing.T) {
	var out strings.Builder
	if code := run(true, true).result(0, &out); code != 1 {
		t.Fatalf("code %d, want 1", code)
	}
	if got := out.String(); !strings.Contains(got, "(T0, T1)") || !strings.Contains(got, "they need logcheck on PATH, a, b;") {
		t.Errorf("report %q, want both tests and the needs once each", got)
	}
}

func TestOneRanPasses(t *testing.T) {
	var out strings.Builder
	if code := run(true, false).result(0, &out); code != 0 || out.Len() != 0 {
		t.Errorf("code %d, report %q; one test ran", code, out.String())
	}
}

func TestNothingMarkedKeepsTheCode(t *testing.T) {
	var out strings.Builder
	if code := run().result(0, &out); code != 0 || out.Len() != 0 {
		t.Errorf("code %d, report %q; -run may select no integration test", code, out.String())
	}
}

func TestFailedRunKeepsItsCode(t *testing.T) {
	var out strings.Builder
	if code := run(true).result(2, &out); code != 2 || out.Len() != 0 {
		t.Errorf("code %d, report %q, want the run's own code", code, out.String())
	}
}
