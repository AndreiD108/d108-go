//go:build integration

package contracttest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if !r.failed || !strings.Contains(r.msg, "2: schema: missing body") {
		t.Errorf("message %q", r.msg)
	}
}

func TestOneRunOverTheJoinedLines(t *testing.T) {
	itest.Test(t)
	out := filepath.Join(t.TempDir(), "seen")
	r := check(t, `/bin/cat "$1" > `+out, [][]byte{[]byte("a\n"), []byte("b\n")})
	if r.failed || r.skipped || r.fatal {
		t.Fatalf("%+v", r)
	}
	seen, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(seen) != "a\nb\n" {
		t.Errorf("logcheck saw %q", seen)
	}
}
