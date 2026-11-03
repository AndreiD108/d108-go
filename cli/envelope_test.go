package cli_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/cli/clitest"
)

func TestEveryEnvelopeNamesTheCommand(t *testing.T) {
	cases := map[string]struct {
		args    []string
		command string
	}{
		"app error":  {[]string{"fail", "remote"}, "fail"},
		"unclassed":  {[]string{"plainerr"}, "plainerr"},
		"panic":      {[]string{"boom"}, "boom"},
		"hook error": {[]string{"hook", "classed"}, "hook"},
		"own key":    {[]string{"mine"}, "custom"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, stderr := clitest.Run(t, tree(t), "", c.args...)
			assert.Equal(t, c.command, envelope(t, stderr)["details"].(map[string]any)["command"], "details.command")
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, stderr := clitest.RunContext(ctx, t, tree(t), "", "wait")
	assert.Equal(t, "wait", envelope(t, stderr)["details"].(map[string]any)["command"], "cancelled: details.command")
}

func TestHelpOfAnUnknownCommandIsUsage(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "help", "nothing")
	require.Equal(t, 2, exit, "stderr %q", stderr)
	require.Empty(t, stdout)
	env := envelope(t, stderr)
	details := env["details"].(map[string]any)
	commands, _ := details["commands"].(map[string]any)
	assert.Equal(t, "usage", env["class"])
	assertFields(t, map[string]any{"command": "", "given": "nothing"}, details)
	assert.NotNil(t, commands["doctor"], "details.commands %v", commands)
	assert.Empty(t, clitest.Lines(t), "help wrote lines")
	exit, _, stderr = clitest.Run(t, tree(t), "", "help", "messages", "nothing")
	details = envelope(t, stderr)["details"].(map[string]any)
	commands, _ = details["commands"].(map[string]any)
	assert.Equal(t, 2, exit)
	assert.Equal(t, "messages", details["command"])
	assert.Equal(t, "Search messages", commands["search"])
	exit, _, stderr = clitest.Run(t, tree(t), "", "help", "messages", "search", "extra")
	assert.Equal(t, 0, exit, "help of a leaf with extra words")
	assert.Contains(t, stderr, "Search messages", "help of a leaf with extra words")
}

func TestCompleteWithoutArgsIsUsage(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "__complete")
	assert.Equal(t, 2, exit)
	assert.Empty(t, stdout)
	assert.Equal(t, "usage", envelope(t, stderr)["class"])
	assert.Empty(t, clitest.Lines(t), "__complete wrote lines")
}
