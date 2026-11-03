package run

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCommandArgs(t *testing.T) {
	names := []string{"pepper", "token"}
	for _, c := range []struct {
		name     string
		in, want []string
	}{
		{name: "separate value", in: []string{"app", "set", "--pepper", "pp-x"}, want: []string{"app", "set", "--pepper", Redacted}},
		{name: "joined value", in: []string{"app", "--pepper=pp-x"}, want: []string{"app", "--pepper=" + Redacted}},
		{name: "empty joined value", in: []string{"app", "--pepper="}, want: []string{"app", "--pepper=" + Redacted}},
		{name: "repeated", in: []string{"app", "--pepper", "a", "--pepper=b"}, want: []string{"app", "--pepper", Redacted, "--pepper=" + Redacted}},
		{name: "two names", in: []string{"app", "--token", "t", "--pepper", "p"}, want: []string{"app", "--token", Redacted, "--pepper", Redacted}},
		{name: "value starting with a dash", in: []string{"app", "--pepper", "-x", "--format", "json"}, want: []string{"app", "--pepper", Redacted, "--format", "json"}},
		{name: "value equal to a named flag", in: []string{"app", "--pepper", "--token", "next"}, want: []string{"app", "--pepper", Redacted, "next"}},
		{name: "after the terminator", in: []string{"app", "--", "--pepper", "p"}, want: []string{"app", "--", "--pepper", Redacted}},
		{name: "trailing flag without value", in: []string{"app", "--pepper"}, want: []string{"app", "--pepper"}},
		{name: "other flags and prefixes", in: []string{"app", "--peppers", "x", "--pepper-file=f", "-p", "y"}, want: []string{"app", "--peppers", "x", "--pepper-file=f", "-p", "y"}},
		{name: "executable named like a flag", in: []string{"--pepper", "x"}, want: []string{"--pepper", "x"}},
	} {
		in := slices.Clone(c.in)
		assert.Equal(t, c.want, CommandArgs(c.in, names), c.name)
		assert.Equal(t, in, c.in, "%s: the input changed", c.name)
	}
	assert.Equal(t, []string{"app", "--pepper", "x"}, CommandArgs([]string{"app", "--pepper", "x"}, nil), "no names")
}
