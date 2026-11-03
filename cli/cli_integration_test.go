//go:build integration

package cli_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/cli/clitest"
	"github.com/AndreiD108/d108-go/contracttest"
	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestLinesPassLogcheck(t *testing.T) {
	itest.Test(t, "logcheck on PATH")
	clitest.Run(t, tree(t), "", "messages", "search", "--force", "deploy")
	clitest.Run(t, tree(t), "", "boom")
	clitest.Run(t, tree(t), "", "messages", "search", "--format", "xml", "deploy")
	clitest.Run(t, tree(t), "", "fail", "remote")
	lines := clitest.Raw(t)
	require.Len(t, lines, 4, "%s", lines)
	contracttest.Check(t, lines)
}
