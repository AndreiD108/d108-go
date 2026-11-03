package atomicfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteCreatesDirAndSetsMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg", "secrets.enc")
	require.NoError(t, Write(path, []byte("one"), 0o600))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "one", string(got))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	dirInfo, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm(), "dir mode")
	require.NoError(t, Write(path, []byte("two"), 0o600))
	got, _ = os.ReadFile(path)
	assert.Equal(t, "two", string(got), "second write")
	entries, _ := os.ReadDir(filepath.Dir(path))
	assert.Len(t, entries, 1, "temp file left behind")
}

func TestWriteLeavesTargetOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	require.NoError(t, Write(path, []byte("keep"), 0o600))
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { assert.NoError(t, os.Chmod(dir, 0o700)) })
	if os.Getuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	require.Error(t, Write(path, []byte("new"), 0o600), "read-only directory")
	got, _ := os.ReadFile(path)
	assert.Equal(t, "keep", string(got), "target changed")
}
