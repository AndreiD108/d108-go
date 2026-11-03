//go:build integration

package agentprobe

import (
	"context"
	"net"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestDial(t *testing.T) {
	itest.Test(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	assert.NoError(t, Dial(t.Context(), l.Addr().String()), "listener not reachable")
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	require.Error(t, Dial(t.Context(), addr), "closed port reachable")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.Error(t, Dial(ctx, addr), "cancelled ctx reachable")
}
