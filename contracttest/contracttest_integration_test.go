//go:build integration

package contracttest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestOutcomes(t *testing.T) {
	itest.Test(t)
	checkOutcomes(t, []outcome{
		{name: "pass", script: "exit 0", lines: good},
		{name: "line fails", script: "echo '1: bad'; exit 1", lines: good, failed: true},
		{name: "usage", script: "exit 2", lines: good, failed: true},
		{name: "signal", script: "kill -9 $$", lines: good, failed: true},
	})
}

func TestReportReachesTheFailure(t *testing.T) {
	itest.Test(t)
	r := check(t, "echo '2: schema: missing body'; exit 1", good)
	assert.True(t, r.failed)
	assert.Contains(t, r.msg, "2: schema: missing body")
}

func TestOneRunOverTheJoinedLines(t *testing.T) {
	itest.Test(t)
	out := filepath.Join(t.TempDir(), "seen")
	r := check(t, `/bin/cat "$1" > `+out, [][]byte{[]byte("a\n"), []byte("b\n")})
	require.False(t, r.failed || r.skipped || r.fatal, "%+v", r)
	seen, err := os.ReadFile(out)
	require.NoError(t, err)
	assert.Equal(t, "a\nb\n", string(seen), "what logcheck saw")
}
