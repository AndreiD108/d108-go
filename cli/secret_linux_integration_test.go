//go:build integration && linux

package cli_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/AndreiD108/d108-go/cli"
	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/internal/itest"
	"github.com/AndreiD108/d108-go/logging"
)

// pty opens a pseudo-terminal pair: the master as a file to type into, the slave as the
// blocking file a real stdin is, with its descriptor for the attribute checks.
func pty(t *testing.T) (master *os.File, slave *os.File, slaveFd int) {
	t.Helper()
	itest.Test(t, "/dev/ptmx")
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	require.NoError(t, unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0), "unlockpt")
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	require.NoError(t, err, "ptsname")
	slaveFd, err = unix.Open("/dev/pts/"+strconv.Itoa(n), unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	require.NoError(t, err, "open slave")
	slave = os.NewFile(uintptr(slaveFd), "stdin")
	t.Cleanup(func() { _ = slave.Close() })
	return master, slave, slaveFd
}

func echoOn(t *testing.T, fd int) bool {
	t.Helper()
	attrs, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	require.NoError(t, err, "tcgetattr")
	return attrs.Lflag&unix.ECHO != 0
}

func nonblocking(t *testing.T, fd int) bool {
	t.Helper()
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	require.NoError(t, err, "fcntl")
	return flags&unix.O_NONBLOCK != 0
}

// waitEchoOff polls until ReadSecret has turned echo off, which is when it is at the read.
func waitEchoOff(t *testing.T, fd int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for echoOn(t, fd) {
		require.False(t, time.Now().After(deadline), "echo stayed on: ReadSecret did not reach the read")
		time.Sleep(time.Millisecond)
	}
}

type result struct {
	err            error
	stdout, stderr string
}

// runSecret runs `tool secret` with the slave as stdin in the background.
func runSecret(ctx context.Context, t *testing.T, slave *os.File) <-chan result {
	t.Helper()
	root := tree(t)
	log := logging.New(cli.IdentityOf(root), logging.Writer(io.Discard), logging.Level(slog.LevelDebug))
	done := make(chan result, 1)
	go func() {
		var out, errOut bytes.Buffer
		err := cli.Execute(logging.NewContext(ctx, log), root, []string{"secret"}, slave, &out, &errOut)
		done <- result{err, out.String(), errOut.String()}
	}()
	return done
}

func TestReadSecretOnATerminal(t *testing.T) {
	master, slave, fd := pty(t)
	require.True(t, echoOn(t, fd), "a fresh pty has echo on")
	done := runSecret(t.Context(), t, slave)
	waitEchoOff(t, fd)
	assert.True(t, nonblocking(t, fd), "stdin is not non-blocking during the read")
	_, err := master.WriteString("hunter2\n")
	require.NoError(t, err)
	select {
	case r := <-done:
		require.NoError(t, r.err)
		assertStdout(t, `{"secret":"hunter2"}`+"\n", r.stdout)
		assert.Equal(t, "Key: \n", r.stderr)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "ReadSecret did not return after the line")
	}
	assert.True(t, echoOn(t, fd), "echo is off after ReadSecret")
	assert.False(t, nonblocking(t, fd), "stdin is non-blocking after ReadSecret")
}

func TestReadSecretCancelledRestoresTheTerminal(t *testing.T) {
	_, slave, fd := pty(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := runSecret(ctx, t, slave)
	waitEchoOff(t, fd)
	cancel()
	select {
	case r := <-done:
		assert.True(t, failure.Is(r.err, failure.Cancelled), "err %v", r.err)
		assert.Empty(t, r.stdout)
		assert.True(t, strings.HasPrefix(r.stderr, "Key: \n"), "stderr %q", r.stderr)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "ReadSecret did not return on cancel")
	}
	assert.True(t, echoOn(t, fd), "echo is off after the cancel")
	assert.False(t, nonblocking(t, fd), "stdin is non-blocking after the cancel")
}
