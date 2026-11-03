//go:build integration

package golden

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/contracttest"
	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

// TestCorpusPassesLogcheck checks every line the corpus writes with logcheck.
func TestCorpusPassesLogcheck(t *testing.T) {
	itest.Test(t, "logcheck on PATH")
	c := load(t)
	log, buf := writer(t, c)
	var lines [][]byte
	for _, tc := range c.Cases {
		if line := write(t, log, buf, tc.Call); len(line) > 0 {
			lines = append(lines, line)
		}
	}
	require.Len(t, lines, 15, "want the 15 cases that write one")
	contracttest.Check(t, lines)
}

// TestCopiesMatchContract fails when the copies here differ from the contract repo next to
// this one; `make sync-contract` refreshes them. It skips when that repo is absent.
func TestCopiesMatchContract(t *testing.T) {
	itest.Test(t, "the contract repo at ../d108")
	for _, pair := range [][2]string{
		{"cases.json", "../../../d108/golden/cases.json"},
		{"log-line.schema.json", "../../../d108/schema/log-line.schema.json"},
	} {
		source, err := os.ReadFile(pair[1])
		if err != nil {
			t.Skipf("contract repo ../d108 not found: %v", err)
		}
		copy, err := os.ReadFile(pair[0])
		require.NoError(t, err)
		assert.Equal(t, string(source), string(copy), "%s differs from %s; run make sync-contract", pair[0], pair[1])
	}
}
