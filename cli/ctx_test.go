package cli_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/cli"
	"github.com/AndreiD108/d108-go/cli/clitest"
	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/logging"
)

func TestRunnerSeesItsCommandThroughCtx(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "where", "x", "--limit", "3")
	assert.Equal(t, 0, exit)
	assertStdout(t, `{"changed":true,"limit":3,"path":"tool where"}`+"\n", stdout)
	assert.Equal(t, "note\n", stderr)
	assert.Equal(t, "where", commandRun(t)["command"])
	exit, stdout, _ = clitest.Run(t, tree(t), "", "where")
	assert.Equal(t, 0, exit)
	assertStdout(t, `{"changed":false,"limit":20,"path":"tool where"}`+"\n", stdout)
}

func TestUseLineNamesTheCommandByItsFirstWord(t *testing.T) {
	exit, _, stderr := clitest.Run(t, tree(t), "", "where", "--help")
	assert.Equal(t, 0, exit)
	assert.Contains(t, stderr, "tool where [thing]")
	_, _, stderr = clitest.Run(t, tree(t), "", "--help")
	assert.Contains(t, stderr, "\n  where ", "root help lists where")
}

func TestAccessorsOutsideARunner(t *testing.T) {
	ctx := context.Background()
	assert.Nil(t, cli.Flags(ctx))
	assert.Empty(t, cli.CommandPath(ctx))
	assert.Same(t, os.Stderr, cli.Stderr(ctx))
	assert.Same(t, os.Stdin, cli.Stdin(ctx))
}

func TestReadSecretPiped(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "hunter2\nsecond line\n", "secret")
	assert.Equal(t, 0, exit)
	assertStdout(t, `{"secret":"hunter2"}`+"\n", stdout)
	assert.Empty(t, stderr)
	exit, stdout, _ = clitest.Run(t, tree(t), "no newline", "secret")
	assert.Equal(t, 0, exit)
	assertStdout(t, `{"secret":"no newline"}`+"\n", stdout)
	exit, stdout, stderr = clitest.Run(t, tree(t), "", "secret")
	assert.Equal(t, 2, exit, "empty stdin")
	assert.Empty(t, stdout, "empty stdin")
	assert.Equal(t, "usage", envelope(t, stderr)["class"], "empty stdin")
}

// runSecretWith runs `tool secret` with stdin as the input in the background.
func runSecretWith(ctx context.Context, t *testing.T, stdin io.Reader) <-chan error {
	t.Helper()
	root := tree(t)
	log := logging.New(cli.IdentityOf(root), logging.Writer(io.Discard), logging.Level(slog.LevelDebug))
	done := make(chan error, 1)
	go func() {
		var out, errOut bytes.Buffer
		done <- cli.Execute(logging.NewContext(ctx, log), root, []string{"secret"}, stdin, &out, &errOut)
	}()
	return done
}

func TestReadSecretCancelEndsABlockedReader(t *testing.T) {
	for name, open := range map[string]func(t *testing.T) io.Reader{
		"io.Pipe": func(t *testing.T) io.Reader {
			r, w := io.Pipe()
			t.Cleanup(func() { _ = w.Close() })
			return r
		},
		"os.Pipe": func(t *testing.T) io.Reader {
			r, w, err := os.Pipe()
			require.NoError(t, err)
			t.Cleanup(func() { _ = w.Close(); _ = r.Close() })
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			done := runSecretWith(ctx, t, open(t))
			time.Sleep(20 * time.Millisecond)
			cancel()
			select {
			case err := <-done:
				assert.True(t, failure.Is(err, failure.Cancelled), "err %v", err)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "ReadSecret did not return on cancel")
			}
		})
	}
}

func TestReadSecretOnACancelledCtxLeavesTheInput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in := strings.NewReader("hunter2\n")
	err := <-runSecretWith(ctx, t, in)
	assert.True(t, failure.Is(err, failure.Cancelled), "err %v", err)
	assert.Equal(t, len("hunter2\n"), in.Len(), "bytes left")
}

func TestReadSecretFromAPipeFile(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	_, err = w.WriteString("hunter2\nrest\n")
	require.NoError(t, err)
	_ = w.Close()
	root := tree(t)
	log := logging.New(cli.IdentityOf(root), logging.Writer(io.Discard), logging.Level(slog.LevelDebug))
	var out, errOut bytes.Buffer
	require.NoError(t, cli.Execute(logging.NewContext(t.Context(), log), root, []string{"secret"}, r, &out, &errOut))
	assertStdout(t, `{"secret":"hunter2"}`+"\n", out.String())
	assert.Empty(t, errOut.String())
	rest, _ := io.ReadAll(r)
	assert.Equal(t, "rest\n", string(rest), "read past the line")
}
