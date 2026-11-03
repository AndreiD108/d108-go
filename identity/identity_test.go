package identity

import (
	"os"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewFillsEveryField(t *testing.T) {
	id := New("myapp")
	assert.Equal(t, "myapp", id.Name)
	assert.Regexp(t, `^[0-9A-HJKMNP-TV-Z]{26}$`, id.InstanceID, "not a ULID")
	assert.Equal(t, os.Getpid(), id.PID)
	assert.NotEmpty(t, id.Version)
	assert.NotEqual(t, id.InstanceID, New("myapp").InstanceID, "two identities share an instance id")
}

func TestEnvPrefix(t *testing.T) {
	assert.Equal(t, "MY_APP_", New("my-app").EnvPrefix(), "derived prefix")
	assert.Equal(t, "MY_", New("myapp", Prefix("MY")).EnvPrefix(), "set prefix")
}

func TestNewRejectsBadNames(t *testing.T) {
	for _, name := range []string{"", "MyApp", "my_app", "-x", "a.b", string(make([]byte, 64))} {
		assert.Panics(t, func() { New(name) }, "New(%q)", name)
	}
}

func TestVersionResolution(t *testing.T) {
	cases := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{"module version", &debug.BuildInfo{Main: debug.Module{Version: "v1.4.2"}}, "v1.4.2"},
		{"devel falls through to vcs", &debug.BuildInfo{
			Main:     debug.Module{Version: "(devel)"},
			Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc1234567890"}, {Key: "vcs.modified", Value: "true"}},
		}, "abc1234-dirty"},
		{"clean tree", &debug.BuildInfo{
			Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc1234567890"}, {Key: "vcs.modified", Value: "false"}},
		}, "abc1234"},
		{"nothing", &debug.BuildInfo{}, "dev"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, versionFromBuildInfo(c.info), c.name)
	}
	version = "1.4.2"
	defer func() { version = "" }()
	assert.Equal(t, "1.4.2", resolveVersion(), "ldflags version")
}
