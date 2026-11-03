//go:build integration

package logging

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/contracttest"
	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/itest"
)

const childEnv = "D108_LOGGING_CHILD_DIR"

func TestMain(m *testing.M) {
	if dir := os.Getenv(childEnv); dir != "" {
		childWriter(dir)
		os.Exit(0)
	}
	os.Exit(itest.Main(m))
}

func TestConcurrentProcesses(t *testing.T) {
	itest.Test(t, "logcheck on PATH")
	if testing.Short() {
		t.Skip("spawns 8 processes")
	}
	dir := t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for p := 0; p < 8; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), childEnv+"="+dir)
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- err
				t.Logf("child: %s", out)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err, "child")
	}
	contracttest.Check(t, fileLines(t, filepath.Join(dir, "golden."+time.Now().UTC().Format("2006-01-02")+".jsonl"), 8*300))
}

// childWriter is the body of a child process: its own logger, 300 lines of mixed sizes.
func childWriter(dir string) {
	id := identity.New("golden")
	log := New(id, Output(OutputFile), Dir(dir), MaxFileBytes(0))
	r := rand.New(rand.NewSource(int64(os.Getpid())))
	for i := 0; i < 300; i++ {
		log.Info("line", "i", i, "pad", strings.Repeat("p", payloadSize(r)))
	}
}

// TestLinesPassLogcheck checks the lines of the unit tests that write odd values, and the
// file 8 goroutines wrote.
func TestLinesPassLogcheck(t *testing.T) {
	itest.Test(t, "logcheck on PATH")
	var lines [][]byte
	for _, write := range contractLines {
		log, buf := capture(t)
		write(log)
		lines = append(lines, buf.Bytes())
	}
	lines = append(lines, writeGoroutines(t)...)
	contracttest.Check(t, lines)
}
