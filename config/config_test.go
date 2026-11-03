package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/identity"
)

type sample struct {
	Workers int               `json:"workers" env:"WORKERS, default=4"`
	Name    string            `json:"name" env:"NAME"`
	DryRun  bool              `json:"dry_run" env:"DRY_RUN, default=true"`
	Token   string            `json:"token" env:"TOKEN" secret:"true"`
	Labels  map[string]string `json:"labels" env:"LABELS"`
	Sync    sync              `json:"sync" env:", prefix=SYNC_"`
	Ignored string
}

type sync struct {
	Interval time.Duration `json:"interval" env:"INTERVAL, default=5m"`
	Channels []string      `json:"channels" env:"CHANNELS"`
}

var id = identity.Identity{Name: "sample-tool", Version: "dev", InstanceID: "01TEST", PID: 1}

// setup gives the test its own Config directory and writes file there when it is not empty.
func setup(t *testing.T, file string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SAMPLE_TOOL_CONFIG_DIR", dir)
	path := filepath.Join(dir, FileName)
	if file != "" {
		require.NoError(t, os.WriteFile(path, []byte(file), 0o600))
	}
	return path
}

func TestPrecedence(t *testing.T) {
	cases := []struct {
		name   string
		file   string
		env    map[string]string
		check  func(t *testing.T, cfg sample)
		source map[string]string
	}{
		{
			name: "neither: defaults",
			check: func(t *testing.T, cfg sample) {
				assert.Equal(t, 4, cfg.Workers)
				assert.True(t, cfg.DryRun)
				assert.Equal(t, 5*time.Minute, cfg.Sync.Interval)
				assert.Empty(t, cfg.Name)
			},
			source: map[string]string{"workers": "default", "name": "default", "sync.interval": "default"},
		},
		{
			name: "file only",
			file: `{"workers": 8, "name": "a", "dry_run": false, "sync": {"interval": "15m", "channels": ["general", "ops"]}}`,
			check: func(t *testing.T, cfg sample) {
				assert.Equal(t, 8, cfg.Workers)
				assert.Equal(t, "a", cfg.Name)
				assert.False(t, cfg.DryRun)
				assert.Equal(t, 15*time.Minute, cfg.Sync.Interval)
				assert.Equal(t, []string{"general", "ops"}, cfg.Sync.Channels)
			},
			source: map[string]string{"workers": "file", "dry_run": "file", "sync.interval": "file", "sync.channels": "file"},
		},
		{
			name: "env only",
			env:  map[string]string{"SAMPLE_TOOL_WORKERS": "2", "SAMPLE_TOOL_SYNC_CHANNELS": "x, y"},
			check: func(t *testing.T, cfg sample) {
				assert.Equal(t, 2, cfg.Workers)
				assert.Equal(t, []string{"x", "y"}, cfg.Sync.Channels)
				assert.Equal(t, 5*time.Minute, cfg.Sync.Interval)
			},
			source: map[string]string{"workers": "env SAMPLE_TOOL_WORKERS", "sync.channels": "env SAMPLE_TOOL_SYNC_CHANNELS", "sync.interval": "default"},
		},
		{
			name: "both: the variable wins",
			file: `{"workers": 8, "sync": {"interval": "15m"}}`,
			env:  map[string]string{"SAMPLE_TOOL_WORKERS": "2"},
			check: func(t *testing.T, cfg sample) {
				assert.Equal(t, 2, cfg.Workers)
				assert.Equal(t, 15*time.Minute, cfg.Sync.Interval)
			},
			source: map[string]string{"workers": "env SAMPLE_TOOL_WORKERS", "sync.interval": "file"},
		},
		{
			name: "explicit zero, false and empty in the file are kept over the defaults",
			file: `{"workers": 0, "dry_run": false, "name": "", "sync": {"interval": "0s"}}`,
			check: func(t *testing.T, cfg sample) {
				assert.Zero(t, cfg.Workers)
				assert.False(t, cfg.DryRun)
				assert.Zero(t, cfg.Sync.Interval)
			},
			source: map[string]string{"workers": "file", "dry_run": "file", "name": "file", "sync.interval": "file"},
		},
		{
			name: "map from an object",
			file: `{"labels": {"team": "ops", "tier": "1"}}`,
			check: func(t *testing.T, cfg sample) {
				assert.Equal(t, map[string]string{"team": "ops", "tier": "1"}, cfg.Labels)
			},
		},
		{
			name: "null is not set",
			file: `{"workers": null, "sync": null}`,
			check: func(t *testing.T, cfg sample) {
				assert.Equal(t, 4, cfg.Workers)
			},
			source: map[string]string{"workers": "default"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, tc.file)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var cfg sample
			require.NoError(t, Load(context.Background(), id, &cfg))
			tc.check(t, cfg)
			got := settings(t)
			for key, want := range tc.source {
				assert.Equal(t, want, got[key]["source"], "source of %s", key)
			}
		})
	}
}

func TestValueSetBeforeLoadIsKept(t *testing.T) {
	setup(t, "")
	cfg := sample{Workers: 2}
	require.NoError(t, Load(context.Background(), id, &cfg))
	assert.Equal(t, 2, cfg.Workers)
}

func TestExplicitEmptyClearsPresetValue(t *testing.T) {
	setup(t, `{"name": "", "sync": {"channels": []}}`)
	t.Setenv("SAMPLE_TOOL_TOKEN", "")
	cfg := sample{Name: "seed", Token: "seed", Sync: sync{Channels: []string{"seed"}}}
	require.NoError(t, Load(context.Background(), id, &cfg))
	assert.Empty(t, cfg.Name)
	assert.Empty(t, cfg.Token)
	assert.Empty(t, cfg.Sync.Channels)
	got := settings(t)
	assert.Equal(t, "file", got["name"]["source"])
	assert.Equal(t, "env SAMPLE_TOOL_TOKEN", got["token"]["source"])
	assert.Equal(t, "unset", got["token"]["value"])
}

type secretGroup struct {
	Auth struct {
		User string `json:"user" env:"USER"`
		Pass string `json:"pass" env:"PASS"`
	} `json:"auth" env:", prefix=AUTH_" secret:"true"`
}

func TestPrefixOff(t *testing.T) {
	setup(t, "")
	t.Setenv("WORKERS", "3")
	t.Setenv("SAMPLE_TOOL_WORKERS", "7")
	var cfg sample
	require.NoError(t, Load(context.Background(), id, &cfg, Prefix("")))
	assert.Equal(t, 3, cfg.Workers)
	assert.Equal(t, "env WORKERS", settings(t)["workers"]["source"])
}

type withRequired struct {
	Key string `json:"key" env:"KEY, required"`
}

func TestErrors(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		env     map[string]string
		cfg     any
		class   failure.Class
		message []string
		next    []string
	}{
		{
			name:    "variable does not parse",
			env:     map[string]string{"SAMPLE_TOOL_WORKERS": "many"},
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"variable SAMPLE_TOOL_WORKERS", `"many"`, "invalid syntax"},
			next:    []string{"SAMPLE_TOOL_WORKERS"},
		},
		{
			name:    "nested variable does not parse",
			env:     map[string]string{"SAMPLE_TOOL_SYNC_INTERVAL": "soon"},
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"variable SAMPLE_TOOL_SYNC_INTERVAL", "invalid duration"},
		},
		{
			name:    "file value does not parse",
			file:    `{"sync": {"interval": "soon"}}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"key sync.interval in ", "config.json", "invalid duration"},
			next:    []string{"sync.interval"},
		},
		{
			name:    "file value of the wrong shape",
			file:    `{"workers": {"n": 1}}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"key workers in ", "expected a value, got an object"},
		},
		{
			name:    "list item with the delimiter",
			file:    `{"sync": {"channels": ["a,b"]}}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"key sync.channels in ", `"a,b"`, "delimiter"},
		},
		{
			name:    "file is not JSON",
			file:    `{"workers": `,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"config.json is not a JSON object"},
		},
		{
			name:    "file is a JSON list",
			file:    `[1]`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"config.json is not a JSON object"},
		},
		{
			name:    "file is null",
			file:    `null`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"config.json is not a JSON object: it is null"},
		},
		{
			name:    "content after the object",
			file:    `{} }`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"content after the JSON object"},
		},
		{
			name:    "unknown key and a group that is not an object",
			file:    `{"worker": 1, "sync": 5, "extra": {"x": 1}}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"key extra is no setting; key sync must be an object; key worker is no setting"},
		},
		{
			name:    "unknown nested key",
			file:    `{"sync": {"intervals": "5m"}}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"key sync.intervals is no setting"},
		},
		{
			name:    "required setting missing",
			cfg:     &withRequired{},
			class:   failure.Usage,
			message: []string{"setting key is required"},
			next:    []string{"set key key in ", "config.json", "SAMPLE_TOOL_KEY"},
		},
		{
			name:    "dotted top-level key",
			file:    `{"sync.interval": "15m"}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{`key sync.interval must be nested: "sync": {"interval": ...}`},
		},
		{
			name:    "dotted nested key",
			file:    `{"sync": {"a.b": 1}}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{`key sync.a.b must be nested: "a": {"b": ...}`},
		},
		{
			name:    "file over the size cap",
			file:    `{"name": "` + strings.Repeat("a", MaxFileSize-11) + `"}`,
			cfg:     &sample{},
			class:   failure.Usage,
			message: []string{"config.json is larger than 1 MiB"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, tc.file)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			err := Load(context.Background(), id, tc.cfg)
			var fe *failure.Error
			require.ErrorAs(t, err, &fe)
			require.Equal(t, tc.class, fe.Class, "error %v", err)
			for _, part := range tc.message {
				assert.Contains(t, fe.Message, part, "message")
			}
			for _, part := range tc.next {
				assert.Contains(t, fe.NextStep, part, "next step")
			}
		})
	}
}

func TestFileAtTheSizeCapLoads(t *testing.T) {
	setup(t, `{"name": "`+strings.Repeat("a", MaxFileSize-12)+`"}`)
	var cfg sample
	require.NoError(t, Load(context.Background(), id, &cfg))
	assert.Len(t, cfg.Name, MaxFileSize-12)
}

type withSecretPIN struct {
	PIN  int      `json:"pin" env:"PIN" secret:"true"`
	Keys []string `json:"keys" env:"KEYS" secret:"true"`
}

type withSecretDefault struct {
	PIN int `json:"pin" env:"PIN, default=$SAMPLE_TOOL_OTHER" secret:"true"`
}

func TestSecretValueIsNotInTheFailure(t *testing.T) {
	const value = "not-a-number-s3cret"
	cases := []struct {
		name    string
		file    string
		env     map[string]string
		cfg     any
		class   failure.Class
		message string
	}{
		{
			name:    "from the environment",
			env:     map[string]string{"SAMPLE_TOOL_PIN": value},
			cfg:     &withSecretPIN{},
			class:   failure.Usage,
			message: "variable SAMPLE_TOOL_PIN has a bad value: it does not parse as int",
		},
		{
			name:    "from the file",
			file:    `{"pin": "` + value + `"}`,
			cfg:     &withSecretPIN{},
			class:   failure.Usage,
			message: "has a bad value: it does not parse as int",
		},
		{
			name:    "file list item with the delimiter",
			file:    `{"keys": ["` + value + `,x"]}`,
			cfg:     &withSecretPIN{},
			class:   failure.Usage,
			message: "key keys in ",
		},
		{
			name:    "default taken from another variable",
			env:     map[string]string{"SAMPLE_TOOL_OTHER": value},
			cfg:     &withSecretDefault{},
			class:   failure.Internal,
			message: "the default of setting pin does not parse: it does not parse as int",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, tc.file)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			err := Load(context.Background(), id, tc.cfg)
			var fe *failure.Error
			require.ErrorAs(t, err, &fe)
			require.Equal(t, tc.class, fe.Class, "error %v", err)
			assert.Contains(t, fe.Message, tc.message)
			assert.NotContains(t, fe.Details, "value", "details carry the value")
			for e := err; e != nil; e = errors.Unwrap(e) {
				assert.NotContains(t, e.Error(), value, "an error in the chain carries the value")
			}
		})
	}
}

func TestRequiredFromFile(t *testing.T) {
	setup(t, `{"key": "k"}`)
	var cfg withRequired
	require.NoError(t, Load(context.Background(), id, &cfg))
	assert.Equal(t, "k", cfg.Key)
}

func TestMissingFileIsFine(t *testing.T) {
	setup(t, "")
	var cfg sample
	require.NoError(t, Load(context.Background(), id, &cfg))
}

type badDefault struct {
	N int `json:"n" env:"N, default=x"`
}

func TestBadDefaultIsInternal(t *testing.T) {
	setup(t, "")
	err := Load(context.Background(), id, &badDefault{})
	assert.Equal(t, failure.Internal, failure.ClassOf(err), "got %v", err)
	assert.ErrorContains(t, err, "default of setting n")
}

func TestBadStructsPanic(t *testing.T) {
	cases := map[string]any{
		"json without env": &struct {
			A int `json:"a"`
		}{},
		"env without json": &struct {
			A int `env:"A"`
		}{},
		"unknown option": &struct {
			A int `json:"a" env:"A, nope"`
		}{},
		"bad variable name": &struct {
			A int `json:"a" env:"a-b"`
		}{},
		"required+default": &struct {
			A int `json:"a" env:"A, required, default=1"`
		}{},
		"prefix on a scalar": &struct {
			A int `json:"a" env:"A, prefix=X_"`
		}{},
		"struct with a name": &struct {
			S sync `json:"s" env:"S, prefix=S_"`
		}{},
		"no variable name": &struct {
			A int `json:"a" env:", required"`
		}{},
		"not a pointer": sample{},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			setup(t, "")
			assert.Panics(t, func() { _ = Load(context.Background(), id, cfg) })
		})
	}
}

type outer struct {
	Inner
	Own *string `json:"own" env:"OWN"`
	Sub *sync   `json:"sub" env:", prefix=SUB_"`
}

type Inner struct {
	Base string `json:"base" env:"BASE, default=b"`
}

func TestEmbeddedAndPointers(t *testing.T) {
	setup(t, `{"base": "f", "own": "o", "sub": {"interval": "1h"}}`)
	var cfg outer
	require.NoError(t, Load(context.Background(), id, &cfg))
	assert.Equal(t, "f", cfg.Base)
	if assert.NotNil(t, cfg.Own) {
		assert.Equal(t, "o", *cfg.Own)
	}
	if assert.NotNil(t, cfg.Sub) {
		assert.Equal(t, time.Hour, cfg.Sub.Interval)
	}
	got := settings(t)
	assert.Equal(t, "f", got["base"]["value"])
	assert.Equal(t, "o", got["own"]["value"])
	assert.Equal(t, "1h0m0s", got["sub.interval"]["value"])
	setup(t, "")
	var empty outer
	require.NoError(t, Load(context.Background(), id, &empty))
	got = settings(t)
	assert.Equal(t, "", got["own"]["value"]) //nolint:testifylint // the item's value is the empty string, not absent
	assert.Equal(t, "5m0s", got["sub.interval"]["value"])
	assert.Equal(t, "b", got["base"]["value"])
}
