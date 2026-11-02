// Package socket gives a daemon its Unix socket and a client its connection to it. The file
// mode is the access control and the user account the trust boundary: the socket's directory
// is 0700, the socket 0600, both owned by the user, and there are no tokens or TLS.
//
//	path := socket.Path(paths.For(id.Name).Runtime, id.Name)
//	ln, err := socket.Listen(ctx, path) // the daemon; serve it with httpserver's Serve
//
//	client := &http.Client{Transport: &http.Transport{
//		DialContext: socket.Dialer(path, "myapp service start"),
//	}}
//	resp, err := client.Get("http://myapp/v1/drafts") // the host is not used
//
// Listen refuses when another daemon holds or answers on the socket, and removes a socket
// file only when nobody answers. The dial refuses a socket or directory another user owns.
// Every refusal is a failure with a next step.
package socket

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/AndreiD108/d108-go/failure"
)

// Test hooks: the user and a file's owner.
var (
	uid     = os.Getuid
	ownerOf = func(fi fs.FileInfo) int { return int(fi.Sys().(*syscall.Stat_t).Uid) }
)

// probeTimeout bounds Listen's check for a daemon that answers on an existing socket.
const probeTimeout = time.Second

// Path is the socket of app in its runtime directory (paths.Paths.Runtime): <runtime>/<app>.sock.
func Path(runtimeDir, app string) string {
	return filepath.Join(runtimeDir, app+".sock")
}

// maxPathLen is the longest socket path that leaves room for the terminating NUL in sun_path
// (108 bytes on Linux, 104 on macOS), so clients in any language can connect.
func maxPathLen() int {
	if runtime.GOOS == "darwin" {
		return 103
	}
	return 107
}

// Listen makes the socket at path for a daemon: the directory created 0700 (or set to 0700
// when the user owns it), a lock beside the socket held until the listener closes, a stale
// socket file removed, the socket 0600. Closing the listener removes the socket file.
func Listen(ctx context.Context, path string) (net.Listener, error) {
	if err := checkLen(path); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fsFailure(err, dir)
	}
	fi, err := ownedDir(dir)
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, fsFailure(err, dir)
		}
	}
	lock, err := acquire(path + ".lock")
	if err != nil {
		return nil, err
	}
	ln, err := listen(ctx, path)
	if err != nil {
		_ = lock.Close() // releases the lock; the listen failure is the error to report
		return nil, err
	}
	return &listener{Listener: ln, lock: lock}, nil
}

func listen(ctx context.Context, path string) (net.Listener, error) {
	if err := clearStale(ctx, path); err != nil {
		return nil, err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", path)
	if err != nil {
		return nil, failure.Wrap(err, failure.Internal, fmt.Sprintf("cannot listen on %s: %v", path, err),
			"check the runtime directory", "path", path)
	}
	// The 0700 directory keeps other users out between bind and chmod; a umask change would
	// affect files the rest of the process creates meanwhile.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close() // removes the socket file; the chmod failure is the error to report
		return nil, fsFailure(err, path)
	}
	return ln, nil
}

// clearStale removes a socket file nobody answers on, and refuses one that is not the user's,
// not a socket, or live.
func clearStale(ctx context.Context, path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fsFailure(err, path)
	}
	if err := checkOwner(fi, path); err != nil {
		return err
	}
	if fi.Mode().Type() != fs.ModeSocket {
		return failure.New(failure.Conflict, path+" exists and is not a socket",
			"move the file away, then start the daemon again", "path", path)
	}
	d := net.Dialer{Timeout: probeTimeout}
	conn, err := d.DialContext(ctx, "unix", path)
	if err == nil {
		_ = conn.Close() // the probe only needed the connect
		return failure.New(failure.Conflict, "another daemon answers on "+path,
			"stop the running daemon first, or use it", "path", path)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return failure.Wrap(err, failure.Internal, fmt.Sprintf("cannot check the socket %s: %v", path, err),
			"check the runtime directory", "path", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fsFailure(err, path)
	}
	return nil
}

// acquire takes the daemon's lock, so two daemons starting at once cannot both clear and bind.
func acquire(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fsFailure(err, path)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close() // the lock failure is the error to report
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, failure.New(failure.Conflict, "another daemon holds "+path,
				"stop the running daemon first, or use it", "path", path)
		}
		return nil, failure.Wrap(err, failure.Internal, fmt.Sprintf("cannot lock %s: %v", path, err),
			"check the runtime directory", "path", path)
	}
	return f, nil
}

// listener releases the lock after the socket closes.
type listener struct {
	net.Listener
	lock *os.File
}

func (l *listener) Close() error {
	err := l.Listener.Close()
	if cerr := l.lock.Close(); err == nil {
		err = cerr
	}
	return err
}

func checkLen(path string) error {
	if n, limit := len(path), maxPathLen(); n > limit {
		return failure.New(failure.Usage,
			fmt.Sprintf("the socket path %s is %d bytes; the limit is %d", path, n, limit),
			"point the app's <APP>_RUNTIME_DIR variable at a shorter directory", "path", path)
	}
	return nil
}

// ownedDir refuses a directory that is a symlink, not a directory, or another user's.
func ownedDir(dir string) (fs.FileInfo, error) {
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, fsFailure(err, dir)
	}
	if !fi.IsDir() {
		return nil, failure.New(failure.Conflict, dir+" is not a directory",
			"move it away, or point the app's <APP>_RUNTIME_DIR variable at a directory you own", "path", dir)
	}
	return fi, checkOwner(fi, dir)
}

func checkOwner(fi fs.FileInfo, path string) error {
	if owner := ownerOf(fi); owner != uid() {
		return failure.New(failure.Permission,
			fmt.Sprintf("%s belongs to user %d, not to this user (%d)", path, owner, uid()),
			"remove it as its owner, or point the app's <APP>_RUNTIME_DIR variable at a directory you own",
			"path", path)
	}
	return nil
}

func fsFailure(err error, path string) error {
	class := failure.Internal
	if errors.Is(err, fs.ErrPermission) {
		class = failure.Permission
	}
	return failure.Wrap(err, class, fmt.Sprintf("cannot access %s: %v", path, err),
		"check the runtime directory", "path", path)
}
