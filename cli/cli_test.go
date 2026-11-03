package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/cli"
	"github.com/AndreiD108/d108-go/cli/clitest"
	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/agentprobe"
)

type hit struct {
	Channel string `json:"channel"`
	Text    string `json:"text"`
}

// tree builds the sample tool: a group with a leaf of three formats, leaves that fail in
// every way the library must handle, and the built-in doctor.
func tree(t *testing.T) *cobra.Command {
	t.Helper()
	t.Cleanup(agentprobe.Off())
	id := identity.Identity{Name: "tool", Version: "test", InstanceID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", PID: os.Getpid()}
	root := cli.Root(id, cli.Short("A sample tool"))
	msg := cli.Group(root, "messages", "Read and search messages")
	search := cli.Command(msg, "search", "Search messages", func(_ context.Context, args []string, out cli.Output) error {
		hits := []hit{{"general", args[0] + " one"}, {"ops", args[0] + " two"}}
		switch out.Format() {
		case cli.JSON:
			return out.JSON(map[string]any{"hits": hits, "count": len(hits)})
		case cli.JSONL:
			for _, h := range hits {
				if err := out.JSONL(h); err != nil {
					return err
				}
			}
			return nil
		case cli.Text:
			for _, h := range hits {
				if err := out.Text("%-8s %s\n", h.Channel, h.Text); err != nil {
					return err
				}
			}
		}
		return nil
	}, cli.Formats(cli.JSON, cli.JSONL, cli.Text))
	search.Args = cobra.ExactArgs(1)
	search.Flags().Bool("force", false, "ignore the cache")
	search.Flags().Int("limit", 20, "hits to return")

	cli.Command(root, "plain", "A leaf without a Formats declaration", func(_ context.Context, _ []string, out cli.Output) error {
		return out.JSON(map[string]string{"format": string(out.Format())})
	})
	cli.Command(root, "twice", "Writes two JSON objects", func(_ context.Context, _ []string, out cli.Output) error {
		if err := out.JSON(map[string]int{"n": 1}); err != nil {
			return err
		}
		return out.JSON(map[string]int{"n": 2})
	})
	fail := cli.Command(root, "fail", "Returns the classed error named by --class", func(_ context.Context, args []string, _ cli.Output) error {
		return failure.New(failure.Class(args[0]), "it failed", "try again", "code", 42)
	})
	fail.Args = cobra.ExactArgs(1)
	cli.Command(root, "plainerr", "Returns an unclassed error", func(context.Context, []string, cli.Output) error {
		return errors.New("disk on fire")
	})
	cli.Command(root, "boom", "Panics", func(context.Context, []string, cli.Output) error {
		panic("boom value")
	})
	cli.Command(root, "wait", "Returns when ctx is cancelled", func(ctx context.Context, _ []string, out cli.Output) error {
		<-ctx.Done()
		return ctx.Err()
	})
	need := cli.Command(root, "need", "Has a required flag", func(context.Context, []string, cli.Output) error { return nil })
	need.Flags().String("id", "", "the id")
	_ = need.MarkFlagRequired("id")
	filled := cli.Command(root, "filled", "A hook fills the required flag", func(_ context.Context, _ []string, out cli.Output) error {
		return out.JSON(map[string]string{"id": "from-hook"})
	})
	filled.Flags().String("id", "", "the id")
	_ = filled.MarkFlagRequired("id")
	filled.PreRun = func(cmd *cobra.Command, _ []string) { _ = cmd.Flags().Set("id", "from-hook") }
	hook := cli.Command(root, "hook", "Fails in PreRunE with the error named by its argument", func(context.Context, []string, cli.Output) error {
		return nil
	})
	hook.Args = cobra.ExactArgs(1)
	hook.PreRunE = func(_ *cobra.Command, args []string) error {
		switch args[0] {
		case "cancel":
			return context.Canceled
		case "classed":
			return failure.New(failure.Auth, "no token", "log in")
		}
		return errors.New("hook broke")
	}
	cli.Command(root, "stdin", "Echoes stdin", func(ctx context.Context, _ []string, out cli.Output) error {
		b, err := io.ReadAll(cli.Stdin(ctx))
		if err != nil {
			return err
		}
		return out.Text("%s\n", b)
	}, cli.Formats(cli.Text))
	where := cli.Command(root, "where [thing]", "Reports what the runner sees through ctx", func(ctx context.Context, _ []string, out cli.Output) error {
		if _, err := io.WriteString(cli.Stderr(ctx), "note\n"); err != nil {
			return err
		}
		limit, _ := cli.Flags(ctx).GetInt("limit")
		return out.JSON(map[string]any{"path": cli.CommandPath(ctx), "limit": limit, "changed": cli.Flags(ctx).Changed("limit")})
	})
	where.Flags().Int("limit", 20, "hits to return")
	cli.Command(root, "mine", "Fails with its own details.command", func(context.Context, []string, cli.Output) error {
		return failure.New(failure.Conflict, "taken", "pick another", "command", "custom")
	})
	cli.Command(root, "secret", "Reads a secret", func(ctx context.Context, _ []string, out cli.Output) error {
		s, err := cli.ReadSecret(ctx, "Key: ")
		if err != nil {
			return err
		}
		return out.JSON(map[string]string{"secret": s})
	})
	return root
}

func envelope(t *testing.T, stderr string) map[string]any {
	t.Helper()
	var env map[string]any
	require.NoError(t, json.Unmarshal([]byte(stderr), &env), "stderr is not one JSON envelope: %q", stderr)
	for _, key := range []string{"class", "message", "next_step"} {
		assert.IsType(t, "", env[key], "envelope lacks %s: %v", key, env)
	}
	return env
}

// commandRun returns the one command.run line of the test's runs.
func commandRun(t *testing.T) map[string]any {
	t.Helper()
	var found map[string]any
	for _, line := range clitest.Lines(t) {
		if line["event_name"] == "command.run" {
			require.Nil(t, found, "two command.run lines: %v and %v", found, line)
			found = line
		}
	}
	require.NotNil(t, found, "no command.run line in %v", clitest.Lines(t))
	return found
}

// assertFields checks each key of want against the decoded line or envelope got.
func assertFields(t *testing.T, want, got map[string]any) {
	t.Helper()
	for k, v := range want {
		assert.Equal(t, v, got[k], k)
	}
}

// assertStdout compares stdout byte for byte: the result's key order and its one newline
// are part of the output.
func assertStdout(t *testing.T, want, stdout string) {
	t.Helper()
	assert.Equal(t, want, stdout, "stdout")
}

func TestDefaultFormatIsTheFirstDeclared(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "messages", "search", "deploy")
	require.Equal(t, 0, exit, "stderr %q", stderr)
	require.Empty(t, stderr)
	var result struct {
		Hits  []hit `json:"hits"`
		Count int   `json:"count"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &result), "stdout %q", stdout)
	require.Equal(t, 2, result.Count, "stdout %q", stdout)
	assert.Equal(t, 1, strings.Count(stdout, "\n"), "json is one line: %q", stdout)
	assertFields(t, map[string]any{
		"command": "messages search", "exit_code": float64(0), "outcome": "ok", "args.flags": "",
	}, commandRun(t))
}

func TestUndeclaredLeafIsJSONOnly(t *testing.T) {
	exit, stdout, _ := clitest.Run(t, tree(t), "", "plain")
	require.Equal(t, 0, exit)
	assertStdout(t, `{"format":"json"}`+"\n", stdout)
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "plain", "--format", "text")
	require.Equal(t, 2, exit)
	require.Empty(t, stdout)
	env := envelope(t, stderr)
	assert.Equal(t, "usage", env["class"])
	details := env["details"].(map[string]any)
	assert.Equal(t, []any{"json"}, details["formats"], "details.formats")
}

func TestFormatSelected(t *testing.T) {
	exit, stdout, _ := clitest.Run(t, tree(t), "", "messages", "search", "--format", "jsonl", "--force", "deploy")
	require.Equal(t, 0, exit)
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	require.Len(t, lines, 2, "jsonl: %q", stdout)
	assert.True(t, strings.HasPrefix(lines[0], `{"channel":"general"`), "jsonl: %q", stdout)
	assert.Equal(t, "--force --format", commandRun(t)["args.flags"])

	exit, stdout, _ = clitest.Run(t, tree(t), "", "messages", "search", "deploy", "--format=text")
	assert.Equal(t, 0, exit, "text")
	assert.True(t, strings.HasPrefix(stdout, "general  deploy one\n"), "text: %q", stdout)
}

func TestFormatRefused(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "messages", "search", "--format", "xml", "deploy")
	require.Equal(t, 2, exit)
	require.Empty(t, stdout)
	env := envelope(t, stderr)
	assert.Equal(t, "usage", env["class"])
	assert.Contains(t, env["next_step"], "json (default), jsonl, text")
	assertFields(t, map[string]any{"outcome": "error", "error.type": "usage", "exit_code": float64(2)}, commandRun(t))
	exit, stdout, stderr = clitest.Run(t, tree(t), "", "messages", "search", "--format=", "deploy")
	assert.Equal(t, 2, exit, "empty --format")
	assert.Empty(t, stdout, "empty --format")
	assert.Equal(t, "usage", envelope(t, stderr)["class"], "empty --format")
}

func TestJSONTwiceIsInternal(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "twice")
	require.Equal(t, 1, exit)
	assertStdout(t, `{"n":1}`+"\n", stdout)
	assert.Equal(t, "internal", envelope(t, stderr)["class"])
}

func TestEnvelopePerClass(t *testing.T) {
	for _, class := range []failure.Class{
		failure.Internal, failure.Usage, failure.Auth, failure.Permission,
		failure.NotFound, failure.Conflict, failure.Remote, failure.Timeout, failure.Cancelled, failure.Terminated,
	} {
		t.Run(string(class), func(t *testing.T) {
			exit, stdout, stderr := clitest.Run(t, tree(t), "", "fail", string(class))
			require.Equal(t, failure.Code(class), exit)
			require.Empty(t, stdout)
			env := envelope(t, stderr)
			assertFields(t, map[string]any{"class": string(class), "message": "it failed", "next_step": "try again"}, env)
			assert.EqualValues(t, 42, env["details"].(map[string]any)["code"], "details.code")
			assertFields(t, map[string]any{"exit_code": float64(failure.Code(class)), "error.type": string(class)}, commandRun(t))
		})
	}
}

func TestUnclassedErrorIsInternal(t *testing.T) {
	exit, _, stderr := clitest.Run(t, tree(t), "", "plainerr")
	env := envelope(t, stderr)
	assert.Equal(t, 1, exit)
	assert.Equal(t, "internal", env["class"])
	assert.Equal(t, "disk on fire", env["details"].(map[string]any)["cause"])
	assert.Equal(t, "disk on fire", commandRun(t)["exception.message"])
}

func TestPanicIsInternal(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "boom")
	require.Equal(t, 1, exit)
	require.Empty(t, stdout)
	env := envelope(t, stderr)
	assert.Equal(t, "internal", env["class"])
	assert.Contains(t, env["details"].(map[string]any)["cause"], "boom value")
	line := commandRun(t)
	assertFields(t, map[string]any{"outcome": "error", "exit_code": float64(1)}, line)
	assert.Contains(t, line["exception.stacktrace"], "cli_test.go")
}

func TestCancelledIs130(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	exit, stdout, stderr := clitest.RunContext(ctx, t, tree(t), "", "wait")
	require.Equal(t, 130, exit, "stderr %q", stderr)
	require.Empty(t, stdout)
	require.Equal(t, "cancelled", envelope(t, stderr)["class"])
	assertFields(t, map[string]any{"outcome": "cancelled", "exit_code": float64(130), "severity_text": "WARN"}, commandRun(t))
}

func TestCobraUsageErrors(t *testing.T) {
	cases := map[string]struct {
		args    []string
		command string
		run     bool
	}{
		"unknown flag":      {[]string{"messages", "search", "--nope", "x"}, "messages search", true},
		"missing argument":  {[]string{"messages", "search"}, "messages search", true},
		"unknown command":   {[]string{"nothing"}, "", false},
		"bare root":         {nil, "", false},
		"bare group":        {[]string{"messages"}, "messages", true},
		"unknown sub":       {[]string{"messages", "nothing"}, "messages", true},
		"flag needs value":  {[]string{"messages", "search", "x", "--limit"}, "messages search", true},
		"flag value parse":  {[]string{"messages", "search", "x", "--limit", "many"}, "messages search", true},
		"root flag no leaf": {[]string{"--format", "json"}, "", false},
		"required flag":     {[]string{"need"}, "need", true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			exit, stdout, stderr := clitest.Run(t, tree(t), "", c.args...)
			require.Equal(t, 2, exit, "stderr %q", stderr)
			require.Empty(t, stdout)
			env := envelope(t, stderr)
			assert.Equal(t, "usage", env["class"])
			assert.Contains(t, env["next_step"], "--help")
			assert.Equal(t, c.command, env["details"].(map[string]any)["command"], "details.command")
			if !c.run {
				assert.Empty(t, clitest.Lines(t), "lines for a root-level usage error")
				return
			}
			assertFields(t, map[string]any{"command": c.command, "error.type": "usage", "exit_code": float64(2)}, commandRun(t))
		})
	}
}

func TestHookMaySetARequiredFlag(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "filled")
	assert.Equal(t, 0, exit, "stderr %q", stderr)
	assertStdout(t, `{"id":"from-hook"}`+"\n", stdout)
	assert.Equal(t, "--id", commandRun(t)["args.flags"])
}

func TestHookErrorsKeepTheirClass(t *testing.T) {
	for arg, want := range map[string]failure.Class{"cancel": failure.Cancelled, "classed": failure.Auth, "plain": failure.Internal} {
		t.Run(arg, func(t *testing.T) {
			exit, _, stderr := clitest.Run(t, tree(t), "", "hook", arg)
			assert.Equal(t, failure.Code(want), exit)
			assert.Equal(t, string(want), envelope(t, stderr)["class"])
			assertFields(t, map[string]any{"error.type": string(want), "command": "hook"}, commandRun(t))
		})
	}
}

func TestIncompleteListsCommands(t *testing.T) {
	_, _, stderr := clitest.Run(t, tree(t), "", "messages")
	details := envelope(t, stderr)["details"].(map[string]any)
	commands, _ := details["commands"].(map[string]any)
	assert.Equal(t, "Search messages", commands["search"], "details.commands")
	_, _, stderr = clitest.Run(t, tree(t), "")
	commands, _ = envelope(t, stderr)["details"].(map[string]any)["commands"].(map[string]any)
	assert.Contains(t, commands, "doctor")
	assert.GreaterOrEqual(t, len(commands), 5, "root commands %v", commands)
}

func TestHelpGoesToStderr(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "messages", "search", "--help")
	require.Equal(t, 0, exit)
	require.Empty(t, stdout)
	for _, want := range []string{"Formats:\n  json (default), jsonl, text", "--force", "--format string"} {
		assert.Contains(t, stderr, want)
	}
	assert.Empty(t, clitest.Lines(t), "help wrote lines")
	exit, stdout, stderr = clitest.Run(t, tree(t), "", "help", "messages")
	assert.Equal(t, 0, exit, "help command")
	assert.Empty(t, stdout, "help command")
	assert.Contains(t, stderr, "search", "help command")
	exit, _, stderr = clitest.Run(t, tree(t), "", "--help")
	assert.Equal(t, 0, exit, "root help")
	assert.Contains(t, stderr, "A sample tool", "root help")
	assert.NotContains(t, stderr, "completion", "root help")
}

func TestDoctor(t *testing.T) {
	exit, stdout, stderr := clitest.Run(t, tree(t), "", "doctor")
	require.Equal(t, 0, exit, "stderr %q", stderr)
	require.Empty(t, stderr)
	for _, want := range []string{"program\n", "  name         tool", "logging\n", "  output  ", "  level   ", "telemetry\n", "  agent  ", "  tracing  "} {
		assert.Contains(t, stdout, want, "doctor text")
	}
	assert.Equal(t, "doctor", commandRun(t)["command"])
}

func TestDoctorJSON(t *testing.T) {
	exit, stdout, _ := clitest.Run(t, tree(t), "", "doctor", "--format", "json")
	require.Equal(t, 0, exit, "stdout %q", stdout)
	var report map[string]map[string]map[string]any
	require.NoError(t, json.Unmarshal([]byte(stdout), &report), "doctor json: %q", stdout)
	assert.Equal(t, "01ARZ3NDEKTSV4RRFFQ69G5FAV", report["program"]["instance_id"]["value"])
	assert.NotEmpty(t, report["logging"]["level"]["source"])
	assert.True(t, strings.HasPrefix(stdout, `{"program":{"name":`), "sections out of order: %q", stdout)
}

func TestTreeRunsOnce(t *testing.T) {
	root := tree(t)
	clitest.Run(t, root, "", "plain")
	assert.Panics(t, func() { clitest.Run(t, root, "", "plain") }, "second run on the same tree")
}

func TestStdinReachesTheRunner(t *testing.T) {
	_, stdout, _ := clitest.Run(t, tree(t), "hello", "stdin")
	assert.Equal(t, "hello\n", stdout)
}
