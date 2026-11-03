// Package agentprobe is doctor's TCP connect to the local collector agent. It is a variable
// so the module's unit tests build reports without dialing.
package agentprobe

import (
	"context"
	"errors"
	"net"
	"time"
)

// Dial opens one TCP connection to addr, bounded by ctx and one second, and closes it.
var Dial = dial

func dial(ctx context.Context, addr string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}

// Off makes Dial fail without a connection and returns the restore, for t.Cleanup.
func Off() (restore func()) {
	prev := Dial
	Dial = func(context.Context, string) error { return errors.New("agent probe off in unit tests") }
	return func() { Dial = prev }
}
