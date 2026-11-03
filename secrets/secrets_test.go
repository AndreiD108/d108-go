package secrets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/doctor"
	"github.com/AndreiD108/d108-go/failure"
	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/agentprobe"
)

var id = identity.Identity{Name: "sample-tool", Version: "dev", InstanceID: "01TEST", PID: 1}

const pepper = "pp-k7q2m4x9wb"

// setup gives the test its own Config directory and a fixed machine id.
func setup(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SAMPLE_TOOL_CONFIG_DIR", dir)
	setMachine(t, machineID{Source: sourceLinux, Value: "machine-a"})
	return dir
}

func setMachine(t *testing.T, m machineID) {
	t.Helper()
	old := readMachine
	readMachine = func() (machineID, error) { return m, nil }
	t.Cleanup(func() { readMachine = old })
}

func TestRoundTrip(t *testing.T) {
	dir := setup(t)
	s := Open(id, pepper)
	require.NoError(t, s.Save("token", "t-1"))
	require.NoError(t, s.Save("other", "o-1"))
	require.NoError(t, s.Save("token", "t-2"))
	for name, want := range map[string]string{"token": "t-2", "other": "o-1"} {
		got, err := s.Load(name)
		require.NoError(t, err, "Load(%s)", name)
		assert.Equal(t, want, got, "Load(%s)", name)
	}
	names, err := s.Names()
	require.NoError(t, err)
	assert.Equal(t, []string{"other", "token"}, names)
	for _, f := range []string{FileName, KeyFileName} {
		info, err := os.Stat(filepath.Join(dir, f))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "%s mode", f)
	}
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "t-2", "the file holds a value in clear")
	assert.NotContains(t, string(data), "token", "the file holds a name in clear")
	// A second Store over the same directory reads what the first wrote.
	got, err := Open(id, pepper).Load("other")
	require.NoError(t, err, "second store")
	assert.Equal(t, "o-1", got, "second store")
}

func TestDeleteAndUnknown(t *testing.T) {
	setup(t)
	s := Open(id, pepper)
	_, err := s.Load("none")
	assert.Equal(t, failure.NotFound, failure.ClassOf(err), "Load on an empty store: %v", err)
	require.NoError(t, s.Save("a", "1"))
	require.NoError(t, s.Delete("a"))
	require.NoError(t, s.Delete("a"), "second Delete")
	_, err = s.Load("a")
	assert.Equal(t, failure.NotFound, failure.ClassOf(err), "after Delete: %v", err)
	names, err := s.Names()
	require.NoError(t, err)
	assert.Empty(t, names)
	err = s.Save("", "x")
	assert.Equal(t, failure.Usage, failure.ClassOf(err), "empty name: %v", err)
}

func TestOtherMachineIsAuth(t *testing.T) {
	dir := setup(t)
	require.NoError(t, Open(id, pepper).Save("token", "t"))
	cases := map[string]machineID{
		"other id":       {Source: sourceLinux, Value: "machine-b"},
		"other platform": {Source: sourceMacOS, Value: "machine-a"},
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			setMachine(t, m)
			s := Open(id, pepper)
			_, err := s.Load("token")
			assert.Equal(t, failure.Auth, failure.ClassOf(err), "Load: %v", err)
			require.ErrorContains(t, err, "cannot be read on this machine")
			err = s.Save("token", "t2")
			assert.Equal(t, failure.Auth, failure.ClassOf(err), "Save: %v", err)
		})
	}
	t.Run("key file lost", func(t *testing.T) {
		require.NoError(t, os.Remove(filepath.Join(dir, KeyFileName)))
		_, err := Open(id, pepper).Load("token")
		assert.Equal(t, failure.Auth, failure.ClassOf(err), "Load: %v", err)
		assert.ErrorContains(t, err, "key file is missing")
	})
}

func TestPepper(t *testing.T) {
	for _, p := range []string{"pp-k7q2m4x9wb", "github.com/someone/public-tool", "", "ü \x00 two\nlines"} {
		t.Run(p, func(t *testing.T) {
			setup(t)
			require.NoError(t, Open(id, p).Save("token", "t"))
			got, err := Open(id, p).Load("token")
			require.NoError(t, err)
			assert.Equal(t, "t", got)
		})
	}
	t.Run("other pepper", func(t *testing.T) {
		setup(t)
		require.NoError(t, Open(id, "pp-aaaaaaaaaa").Save("token", "t"))
		for _, other := range []string{"pp-bbbbbbbbbb", "", "pp-aaaaaaaaaa\x00"} {
			s := Open(id, other)
			_, err := s.Load("token")
			assert.Equal(t, failure.Auth, failure.ClassOf(err), "Load with %q: %v", other, err)
			err = s.Save("token", "t2")
			assert.Equal(t, failure.Auth, failure.ClassOf(err), "Save with %q: %v", other, err)
		}
	})
}

func TestDamagedFileIsAuth(t *testing.T) {
	dir := setup(t)
	s := Open(id, pepper)
	require.NoError(t, s.Save("token", "t"))
	path := filepath.Join(dir, FileName)
	for name, content := range map[string]string{
		"not json":      "{",
		"other version": `{"version":2,"kdf":"hkdf-sha256","cipher":"aes-256-gcm","machine_id_source":"linux-machine-id","nonce":"AAAAAAAAAAAAAAAA","ciphertext":"AA=="}`,
		"bad nonce":     `{"version":1,"kdf":"hkdf-sha256","cipher":"aes-256-gcm","machine_id_source":"linux-machine-id","nonce":"AA==","ciphertext":"AA=="}`,
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			_, err := s.Load("token")
			assert.Equal(t, failure.Auth, failure.ClassOf(err), "Load: %v", err)
			assert.ErrorIs(t, err, errFormat)
		})
	}
	t.Run("ciphertext changed", func(t *testing.T) {
		// Save refuses a file it cannot open, so start the file again.
		require.NoError(t, os.Remove(path))
		require.NoError(t, Open(id, pepper).Save("token", "t"))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var env envelope
		require.NoError(t, json.Unmarshal(data, &env))
		ct, _ := base64.StdEncoding.DecodeString(env.Ciphertext)
		ct[0] ^= 1
		env.Ciphertext = base64.StdEncoding.EncodeToString(ct)
		data, _ = json.Marshal(env)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		_, err = s.Load("token")
		assert.Equal(t, failure.Auth, failure.ClassOf(err), "Load: %v", err)
		assert.ErrorIs(t, err, errOpen)
	})
}

func TestConcurrentSaves(t *testing.T) {
	setup(t)
	s := Open(id, pepper)
	var wg sync.WaitGroup
	for g := range 2 {
		wg.Go(func() {
			for i := range 20 {
				assert.NoError(t, s.Save("k", strings.Repeat("ab", g+i)))
			}
		})
	}
	wg.Wait()
	v, err := s.Load("k")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(v, "ab"), "after the saves: %q", v)
	assert.Equal(t, 0, len(v)%2, "after the saves: %q", v)
}

// TestFirstSavesFromTwoStores: two stores (two processes) saving into an empty directory at
// once must end with one key file that opens the secrets file, whichever write came last.
func TestFirstSavesFromTwoStores(t *testing.T) {
	for range 50 {
		setup(t)
		a, b := Open(id, pepper), Open(id, pepper)
		var wg sync.WaitGroup
		for i, s := range []*Store{a, b} {
			wg.Go(func() {
				assert.NoError(t, s.Save("k", strings.Repeat("x", i+1)))
			})
		}
		wg.Wait()
		v, err := Open(id, pepper).Load("k")
		require.NoError(t, err, "after two first saves")
		require.Contains(t, []string{"x", "xx"}, v, "after two first saves")
	}
}

func TestFailedFirstSavePublishesNoKey(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := setup(t)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { assert.NoError(t, os.Chmod(dir, 0o700)) })
	err := Open(id, pepper).Save("k", "v")
	assert.Equal(t, failure.Permission, failure.ClassOf(err), "Save: %v", err)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "files left after the failed save")
}

func TestDoctorSection(t *testing.T) {
	setup(t)
	s := Open(id, pepper)
	t.Cleanup(agentprobe.Off())
	section := func() map[string]map[string]any {
		data, err := json.Marshal(doctor.Build(context.Background(), id))
		require.NoError(t, err)
		var report map[string]map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &report))
		return report["secrets"]
	}
	assert.Equal(t, "none", section()["stored"]["value"], "empty")
	require.NoError(t, s.Save("token", "t"))
	got := section()
	assert.Len(t, got, 1, "one secret: %v", got)
	assert.Equal(t, "stored", got["token"]["value"])
	assert.NotContains(t, got["token"], "note", "value leaked into the report")
	setMachine(t, machineID{Source: sourceLinux, Value: "machine-b"})
	got = section()
	require.NotNil(t, got["error"], "other machine: %v", got)
	assert.Equal(t, "enter the secrets again", got["error"]["note"])
}

// TestFixture opens the contract's envelope: the bytes every d108 library must read.
func TestFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/secrets.json")
	require.NoError(t, err)
	var fx struct {
		KeyFile         string            `json:"key_file"`
		MachineIDSource string            `json:"machine_id_source"`
		MachineID       string            `json:"machine_id"`
		Pepper          string            `json:"pepper"`
		Envelope        string            `json:"envelope"`
		Values          map[string]string `json:"values"`
	}
	require.NoError(t, json.Unmarshal(data, &fx))
	dir := setup(t)
	setMachine(t, machineID{Source: fx.MachineIDSource, Value: fx.MachineID})
	keyFile, err := base64.StdEncoding.DecodeString(fx.KeyFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, KeyFileName), keyFile, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, FileName), []byte(fx.Envelope), 0o600))
	require.NotEmpty(t, fx.Pepper, "fixture lacks its pepper")
	require.NotEmpty(t, fx.Values, "fixture lacks its values")
	s := Open(id, fx.Pepper)
	for name, want := range fx.Values {
		got, err := s.Load(name)
		require.NoError(t, err, "Load(%s)", name)
		assert.Equal(t, want, got, "Load(%s)", name)
	}
}
