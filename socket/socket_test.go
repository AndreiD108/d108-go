package socket

import (
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/failure"
)

// sockPath is a socket path under a short temp directory; t.TempDir paths can pass the
// sun_path limit.
func sockPath(t *testing.T) string {
	t.Helper()
	base, err := os.MkdirTemp("", "sk")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	return Path(filepath.Join(base, "app"), "app")
}

func listenT(t *testing.T, path string) net.Listener {
	t.Helper()
	ln, err := Listen(context.Background(), path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// staleSocket leaves a socket file at path that nobody answers on.
func staleSocket(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	ln, err := net.Listen("unix", path)
	require.NoError(t, err)
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
}

func wantClass(t *testing.T, err error, class failure.Class) {
	t.Helper()
	require.True(t, failure.Is(err, class), "got %v, want class %s", err, class)
}

// otherOwner makes files named base look owned by another user.
func otherOwner(t *testing.T, base string) {
	t.Helper()
	orig := ownerOf
	ownerOf = func(fi fs.FileInfo) int {
		if fi.Name() == base {
			return uid() + 1
		}
		return orig(fi)
	}
	t.Cleanup(func() { ownerOf = orig })
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	require.NoError(t, err)
	return fi.Mode()
}

func TestListenModesAndRemoveOnClose(t *testing.T) {
	path := sockPath(t)
	ln, err := Listen(context.Background(), path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), mode(t, filepath.Dir(path)).Perm(), "dir mode")
	m := mode(t, path)
	assert.Equal(t, fs.ModeSocket, m.Type(), "socket mode")
	assert.Equal(t, fs.FileMode(0o600), m.Perm(), "socket mode")
	require.NoError(t, ln.Close())
	_, err = os.Lstat(path)
	require.ErrorIs(t, err, fs.ErrNotExist, "socket file after Close")
	listenT(t, path) // the lock was released
}

func TestListenNarrowsAnOwnedDirectory(t *testing.T) {
	path := sockPath(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	listenT(t, path)
	assert.Equal(t, fs.FileMode(0o700), mode(t, filepath.Dir(path)).Perm(), "dir mode")
}

func TestListenReplacesAStaleSocket(t *testing.T) {
	path := sockPath(t)
	staleSocket(t, path)
	ln := listenT(t, path)
	go func() {
		if c, err := ln.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	conn, err := dial(context.Background(), path, "start")
	require.NoError(t, err)
	_ = conn.Close()
}

func TestListenRefusesALiveSocket(t *testing.T) {
	path := sockPath(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	other, err := net.Listen("unix", path)
	require.NoError(t, err)
	defer func() { _ = other.Close() }()
	_, err = Listen(context.Background(), path)
	wantClass(t, err, failure.Conflict)
	_, err = os.Lstat(path)
	assert.NoError(t, err, "the live socket was removed")
}

func TestListenRefusesWhileAnotherHoldsTheLock(t *testing.T) {
	path := sockPath(t)
	listenT(t, path)
	_, err := Listen(context.Background(), path)
	wantClass(t, err, failure.Conflict)
}

func TestListenRefusesAFileThatIsNotASocket(t *testing.T) {
	path := sockPath(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	_, err := Listen(context.Background(), path)
	wantClass(t, err, failure.Conflict)
	assert.True(t, mode(t, path).IsRegular(), "the file was replaced")
}

func TestListenRefusesAnotherUsersFiles(t *testing.T) {
	t.Run("socket", func(t *testing.T) {
		path := sockPath(t)
		staleSocket(t, path)
		otherOwner(t, filepath.Base(path))
		_, err := Listen(context.Background(), path)
		wantClass(t, err, failure.Permission)
		_, err = os.Lstat(path)
		assert.NoError(t, err, "another user's socket was removed")
	})
	t.Run("directory", func(t *testing.T) {
		path := sockPath(t)
		otherOwner(t, filepath.Base(filepath.Dir(path)))
		_, err := Listen(context.Background(), path)
		wantClass(t, err, failure.Permission)
	})
	t.Run("symlinked directory", func(t *testing.T) {
		path := sockPath(t)
		target := filepath.Join(filepath.Dir(filepath.Dir(path)), "elsewhere")
		require.NoError(t, os.Mkdir(target, 0o700))
		require.NoError(t, os.Symlink(target, filepath.Dir(path)))
		_, err := Listen(context.Background(), path)
		wantClass(t, err, failure.Conflict)
	})
}

func TestListenRefusesALongPath(t *testing.T) {
	base := sockPath(t)
	path := filepath.Join(filepath.Dir(base), strings.Repeat("a", maxPathLen()), "app.sock")
	_, err := Listen(context.Background(), path)
	wantClass(t, err, failure.Usage)
	_, err = os.Lstat(filepath.Dir(path))
	assert.ErrorIs(t, err, fs.ErrNotExist, "Listen made the directory")
}

func TestDialRefusesAnotherUsersFiles(t *testing.T) {
	t.Run("socket", func(t *testing.T) {
		path := sockPath(t)
		listenT(t, path)
		otherOwner(t, filepath.Base(path))
		_, err := Dialer(path, "start")(context.Background(), "tcp", "app:80")
		wantClass(t, err, failure.Permission)
	})
	t.Run("directory", func(t *testing.T) {
		path := sockPath(t)
		listenT(t, path)
		otherOwner(t, filepath.Base(filepath.Dir(path)))
		_, err := Dialer(path, "start")(context.Background(), "tcp", "app:80")
		wantClass(t, err, failure.Permission)
	})
}

// TestDialRefusesASymlink checks the owner check cannot pass on the user's own link to a
// socket the link does not own.
func TestDialRefusesASymlink(t *testing.T) {
	target := sockPath(t)
	ln := listenT(t, target)
	go func() {
		if c, err := ln.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	path := sockPath(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.Symlink(target, path))
	_, err := dial(context.Background(), path, "start")
	wantClass(t, err, failure.Conflict)
}

func TestDialWithoutADaemonNamesTheStartCommand(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"no directory": func(*testing.T, string) {},
		"no socket": func(t *testing.T, path string) {
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		},
		"stale socket": staleSocket,
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			path := sockPath(t)
			setup(t, path)
			_, err := dial(context.Background(), path, "myapp service start")
			wantClass(t, err, failure.Remote)
			assert.Contains(t, failure.From(err).NextStep, "myapp service start")
		})
	}
}
