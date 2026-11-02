package socket

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"github.com/AndreiD108/d108-go/failure"
)

// Dialer returns an http.Transport DialContext that connects to the socket at path whatever
// the request's host. It refuses a socket or directory another user owns (permission), a
// symlink or other file in place of the socket (conflict), and
// fails as remote with start as the next step when no daemon answers.
func Dialer(path, start string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dial(ctx, path, start)
	}
}

func dial(ctx context.Context, path, start string) (net.Conn, error) {
	if _, err := ownedDir(filepath.Dir(path)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, noDaemon(path, start, err)
		}
		return nil, err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, noDaemon(path, start, err)
	}
	if err != nil {
		return nil, fsFailure(err, path)
	}
	if err := checkOwner(fi, path); err != nil {
		return nil, err
	}
	// The dial follows a symlink, so only a socket file itself passes the owner check.
	if fi.Mode().Type() != fs.ModeSocket {
		return nil, failure.New(failure.Conflict, path+" is not a socket",
			"move the file away, then start the daemon: "+start, "path", path)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	switch {
	case err == nil:
		return conn, nil
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, fs.ErrNotExist):
		return nil, noDaemon(path, start, err)
	case ctx.Err() != nil:
		return nil, err
	default:
		return nil, failure.Wrap(err, failure.Internal, fmt.Sprintf("cannot connect to %s: %v", path, err),
			"check the runtime directory", "path", path)
	}
}

func noDaemon(path, start string, cause error) error {
	return failure.Wrap(cause, failure.Remote, "no daemon answers on "+path,
		"start it: "+start, "path", path)
}
