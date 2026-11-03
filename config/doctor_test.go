package config

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/doctor"
	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/internal/agentprobe"
)

func settings(t *testing.T) map[string]map[string]any {
	t.Helper()
	t.Cleanup(agentprobe.Off())
	data, err := json.Marshal(doctor.Build(context.Background(), id))
	require.NoError(t, err)
	var report map[string]map[string]map[string]any
	require.NoError(t, json.Unmarshal(data, &report))
	return report["settings"]
}

func TestSecretGroupHidesChildren(t *testing.T) {
	setup(t, `{"auth": {"user": "u"}}`)
	require.NoError(t, Load(context.Background(), id, &secretGroup{}))
	got := settings(t)
	assert.Equal(t, "set", got["auth.user"]["value"])
	assert.Equal(t, "unset", got["auth.pass"]["value"])
}

func TestDoctorItems(t *testing.T) {
	setup(t, `{"token": "s3cret", "labels": {"b": "2", "a": "1"}, "sync": {"channels": ["general", "ops"]}}`)
	var cfg sample
	require.NoError(t, Load(context.Background(), id, &cfg))
	got := settings(t)
	for key, want := range map[string][2]string{
		"token":         {"set", "file"},
		"labels":        {"a=1, b=2", "file"},
		"sync.channels": {"general, ops", "file"},
		"sync.interval": {"5m0s", "default"},
		"workers":       {"4", "default"},
		"dry_run":       {"true", "default"},
	} {
		assert.Equal(t, want[0], got[key]["value"], "%s value", key)
		assert.Equal(t, want[1], got[key]["source"], "%s source", key)
	}
	assert.NotContains(t, got, "ignored", "a field without tags is listed")
	assert.Len(t, got, 7)
	// The snapshot does not follow later writes to the struct.
	cfg.Workers = 9
	assert.Equal(t, "4", settings(t)["workers"]["value"], "doctor follows the struct after Load")
}

func TestSecretUnset(t *testing.T) {
	setup(t, "")
	var cfg sample
	require.NoError(t, Load(context.Background(), id, &cfg))
	assert.Equal(t, "unset", settings(t)["token"]["value"])
}

func TestLoadFailureKeepsTheDoctorSection(t *testing.T) {
	setup(t, `{"workers": 2, "name": "x", "dry_run": "yes"}`)
	var cfg sample
	err := Load(context.Background(), id, &cfg)
	require.True(t, failure.Is(err, failure.Usage), "err = %v", err)
	got := settings(t)
	assert.Equal(t, "2", got["workers"]["value"])
	assert.Equal(t, "file", got["workers"]["source"])
	assert.Equal(t, "x", got["name"]["value"])
	assert.NotContains(t, got, "dry_run", "the failed setting is listed")
	assert.NotContains(t, got, "token", "a setting after the failed one is listed")
	assert.Equal(t, failure.From(err).Message, got["error"]["value"])
	assert.Equal(t, failure.From(err).NextStep, got["error"]["note"])

	setup(t, `[1]`)
	err = Load(context.Background(), id, &cfg)
	require.Error(t, err, "a file that is not an object must fail")
	got = settings(t)
	assert.Len(t, got, 1, "want the error item alone")
	assert.Equal(t, failure.From(err).Message, got["error"]["value"])
}
