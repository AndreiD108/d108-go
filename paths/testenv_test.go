package paths_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/config"
	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/logging"
	"github.com/AndreiD108/d108-go/paths"
	"github.com/AndreiD108/d108-go/tracing"
)

func setenv(t *testing.T, env []string) {
	t.Helper()
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		t.Setenv(name, value)
	}
}

func TestTestEnvPutsEveryDirectoryUnderDir(t *testing.T) {
	env := paths.TestEnv("MY_TOOL", "/tmp/x")
	assert.Equal(t, []string{
		"MY_TOOL_CONFIG_DIR=/tmp/x/config", "MY_TOOL_DATA_DIR=/tmp/x/data", "MY_TOOL_STATE_DIR=/tmp/x/state",
		"MY_TOOL_LOGS_DIR=/tmp/x/logs", "MY_TOOL_CACHE_DIR=/tmp/x/cache", "MY_TOOL_RUNTIME_DIR=/tmp/x/run", "LOG_OUTPUT=stderr",
		"OTEL_SDK_DISABLED=true",
	}, env)
	setenv(t, env)
	assert.Equal(t, paths.Paths{
		Config: "/tmp/x/config", Data: "/tmp/x/data", State: "/tmp/x/state",
		Logs: "/tmp/x/logs", Cache: "/tmp/x/cache", Runtime: "/tmp/x/run",
	}, paths.For("my-tool"))
	s := logging.Resolve(identity.New("my-tool"))
	assert.Equal(t, logging.OutputStderr, s.Output)
	assert.Equal(t, "LOG_OUTPUT", s.OutputSource)
	assert.False(t, tracing.Enabled(), "the run would send spans to the real agent")
}

// The helper sets LOG_OUTPUT only; the app's own variable, inherited from the parent, wins.
func TestTestEnvDoesNotClearTheAppVariable(t *testing.T) {
	t.Setenv("MY_TOOL_LOG_OUTPUT", "file")
	setenv(t, paths.TestEnv("MY_TOOL", t.TempDir()))
	s := logging.Resolve(identity.New("my-tool"))
	assert.Equal(t, logging.OutputFile, s.Output)
	assert.Equal(t, "MY_TOOL_LOG_OUTPUT", s.OutputSource)
}

func TestPrefixFormIsWithoutTheUnderscore(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	t.Setenv("MT_DATA_DIR", "/srv/mt")
	t.Setenv("MY_TOOL_DATA_DIR", "/srv/my-tool")
	assert.Equal(t, "/srv/mt", paths.For("my-tool", paths.Prefix("MT")).Data, `Prefix("MT")`)
	assert.Equal(t, "/srv/my-tool", paths.For("my-tool", paths.Prefix("")).Data, `Prefix("") takes the derived prefix`)
	id := identity.New("my-tool", identity.Prefix("MT"))
	assert.Equal(t, "/srv/mt", paths.For(id.Name, paths.Prefix(id.Prefix)).Data, "through the identity's prefix")
	for name, fn := range map[string]func(){
		"paths.Prefix":  func() { paths.Prefix("MT_") },
		"paths.TestEnv": func() { paths.TestEnv("MT_", "/tmp/x") },
		"config.Prefix": func() { config.Prefix("MT_") },
	} {
		assert.Panics(t, fn, "%s with a trailing underscore", name)
	}
}

type foreign struct {
	Workers int `json:"workers" env:"WORKERS"`
}

func TestConfigPrefixForm(t *testing.T) {
	dir := t.TempDir()
	setenv(t, paths.TestEnv("MY_TOOL", dir))
	t.Setenv("MT_WORKERS", "5")
	t.Setenv("MY_TOOL_WORKERS", "7")
	var cfg foreign
	require.NoError(t, config.Load(context.Background(), identity.New("my-tool"), &cfg, config.Prefix("MT")))
	assert.Equal(t, 5, cfg.Workers, "want MT_WORKERS")
}
