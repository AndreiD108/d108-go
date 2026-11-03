package paths

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func fake(goos string, env map[string]string) resolver {
	return resolver{
		app:    "myapp",
		prefix: "MYAPP_",
		goos:   goos,
		home:   "/home/u",
		getenv: func(k string) string { return env[k] },
		uid:    1000,
	}
}

func TestLinuxDefaults(t *testing.T) {
	assert.Equal(t, Paths{
		Config:  "/home/u/.config/myapp",
		Data:    "/home/u/.local/share/myapp",
		State:   "/home/u/.local/state/myapp",
		Logs:    "/home/u/.local/state/myapp/logs",
		Cache:   "/home/u/.cache/myapp",
		Runtime: "/tmp/myapp-1000",
	}, fake("linux", nil).resolve())
}

func TestDarwinDefaults(t *testing.T) {
	assert.Equal(t, Paths{
		Config:  "/home/u/Library/Application Support/myapp/config",
		Data:    "/home/u/Library/Application Support/myapp/data",
		State:   "/home/u/Library/Application Support/myapp/state",
		Logs:    "/home/u/Library/Logs/myapp",
		Cache:   "/home/u/Library/Caches/myapp",
		Runtime: "/tmp/myapp-1000",
	}, fake("darwin", nil).resolve())
}

func TestResolutionOrder(t *testing.T) {
	env := map[string]string{
		"MYAPP_CONFIG_DIR": "/cfg",
		"XDG_CONFIG_HOME":  "/xdg/config",
		"XDG_STATE_HOME":   "/xdg/state",
		"XDG_RUNTIME_DIR":  "/run/user/1000",
		"TMPDIR":           "/var/tmp",
	}
	got := fake("linux", env).resolve()
	assert.Equal(t, "/cfg", got.Config, "app variable must win")
	assert.Equal(t, "/xdg/state/myapp", got.State, "XDG_STATE_HOME")
	assert.Equal(t, "/xdg/state/myapp/logs", got.Logs, "Logs must follow State on Linux")
	assert.Equal(t, "/run/user/1000/myapp", got.Runtime, "XDG_RUNTIME_DIR")

	env["MYAPP_LOGS_DIR"] = "/var/log/myapp"
	got = fake("darwin", env).resolve()
	assert.Equal(t, "/var/log/myapp", got.Logs, "LOGS_DIR override on macOS")
	assert.Equal(t, "/var/tmp/myapp", got.Runtime, "TMPDIR on macOS")
	assert.Equal(t, "/xdg/state/myapp", got.State, "XDG applies on macOS too")
}

func TestForUsesTheEnvironment(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	t.Setenv("MY_TOOL_DATA_DIR", "/srv/data")
	assert.Equal(t, "/srv/data", For("my-tool").Data)
	assert.NotEqual(t, "/srv/data", For("my-tool", Prefix("MT")).Data, "a custom prefix must not read MY_TOOL_DATA_DIR")
}
