package itest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.Equal(t, 1, run(true, true).result(0, &out))
	assert.Contains(t, out.String(), "(T0, T1)")
	assert.Contains(t, out.String(), "they need logcheck on PATH, a, b;", "the needs once each")
}

func TestOneRanPasses(t *testing.T) {
	var out strings.Builder
	assert.Equal(t, 0, run(true, false).result(0, &out))
	assert.Empty(t, out.String())
}

func TestNothingMarkedKeepsTheCode(t *testing.T) {
	var out strings.Builder
	assert.Equal(t, 0, run().result(0, &out), "-run may select no integration test")
	assert.Empty(t, out.String())
}

func TestFailedRunKeepsItsCode(t *testing.T) {
	var out strings.Builder
	assert.Equal(t, 2, run(true).result(2, &out), "the run's own code")
	assert.Empty(t, out.String())
}
