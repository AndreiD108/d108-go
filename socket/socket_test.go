package socket

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AndreiD108/d108-go/failure"
)

// sockPath is a socket path under a short temp directory; t.TempDir paths can pass the
// sun_path limit.
func sockPath(t *testing.T) string {
	t.Helper()
	base, err := os.MkdirTemp("", "sk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	return Path(filepath.Join(base, "app"), "app")
}

func listenT(t *testing.T, path string) net.Listener {
	t.Helper()
	ln, err := Listen(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// staleSocket leaves a socket file at path that nobody answers on.
func staleSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
}

func wantClass(t *testing.T, err error, class failure.Class) {
	t.Helper()
	if !failure.Is(err, class) {
		t.Fatalf("got %v, want class %s", err, class)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode()
}

func TestListenModesAndRemoveOnClose(t *testing.T) {
	path := sockPath(t)
	ln, err := Listen(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if m := mode(t, filepath.Dir(path)); m.Perm() != 0o700 {
		t.Errorf("dir mode %v", m)
	}
	if m := mode(t, path); m.Type() != fs.ModeSocket || m.Perm() != 0o600 {
		t.Errorf("socket mode %v", m)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("socket file after Close: %v", err)
	}
	listenT(t, path) // the lock was released
}

func TestListenNarrowsAnOwnedDirectory(t *testing.T) {
	path := sockPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	listenT(t, path)
	if m := mode(t, filepath.Dir(path)); m.Perm() != 0o700 {
		t.Errorf("dir mode %v", m)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
}

func TestListenRefusesALiveSocket(t *testing.T) {
	path := sockPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	other, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	_, err = Listen(context.Background(), path)
	wantClass(t, err, failure.Conflict)
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("the live socket was removed: %v", err)
	}
}

func TestListenRefusesWhileAnotherHoldsTheLock(t *testing.T) {
	path := sockPath(t)
	listenT(t, path)
	_, err := Listen(context.Background(), path)
	wantClass(t, err, failure.Conflict)
}

func TestListenRefusesAFileThatIsNotASocket(t *testing.T) {
	path := sockPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Listen(context.Background(), path)
	wantClass(t, err, failure.Conflict)
	if m := mode(t, path); !m.IsRegular() {
		t.Errorf("the file was replaced: %v", m)
	}
}

func TestListenRefusesAnotherUsersFiles(t *testing.T) {
	t.Run("socket", func(t *testing.T) {
		path := sockPath(t)
		staleSocket(t, path)
		otherOwner(t, filepath.Base(path))
		_, err := Listen(context.Background(), path)
		wantClass(t, err, failure.Permission)
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("another user's socket was removed: %v", err)
		}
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
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		_, err := Listen(context.Background(), path)
		wantClass(t, err, failure.Conflict)
	})
}

func TestListenRefusesALongPath(t *testing.T) {
	base := sockPath(t)
	path := filepath.Join(filepath.Dir(base), strings.Repeat("a", maxPathLen()), "app.sock")
	_, err := Listen(context.Background(), path)
	wantClass(t, err, failure.Usage)
	if _, err := os.Lstat(filepath.Dir(path)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Listen made the directory: %v", err)
	}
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
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	_, err := dial(context.Background(), path, "start")
	wantClass(t, err, failure.Conflict)
}

func TestDialWithoutADaemonNamesTheStartCommand(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"no directory": func(*testing.T, string) {},
		"no socket": func(t *testing.T, path string) {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"stale socket": staleSocket,
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			path := sockPath(t)
			setup(t, path)
			_, err := dial(context.Background(), path, "myapp service start")
			wantClass(t, err, failure.Remote)
			if f := failure.From(err); !strings.Contains(f.NextStep, "myapp service start") {
				t.Errorf("next step %q", f.NextStep)
			}
		})
	}
}
