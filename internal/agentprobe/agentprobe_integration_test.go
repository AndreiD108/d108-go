//go:build integration

package agentprobe

import (
	"context"
	"net"
	"os"
	"testing"

	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestDial(t *testing.T) {
	itest.Test(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := Dial(t.Context(), l.Addr().String()); err != nil {
		t.Errorf("listener not reachable: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Dial(t.Context(), addr); err == nil {
		t.Error("closed port reachable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Dial(ctx, addr); err == nil {
		t.Error("cancelled ctx reachable")
	}
}
