//go:build integration

package secrets

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

// TestFixtureMatchesContract fails when testdata/secrets.json differs from the contract repo
// next to this one; `make sync-contract` refreshes it.
func TestFixtureMatchesContract(t *testing.T) {
	itest.Test(t, "the contract repo at ../d108")
	source, err := os.ReadFile("../../d108/golden/secrets.json")
	if err != nil {
		t.Skipf("contract repo ../d108 not found: %v", err)
	}
	data, err := os.ReadFile("testdata/secrets.json")
	require.NoError(t, err)
	assert.Equal(t, string(source), string(data), "testdata/secrets.json differs from the contract repo; run make sync-contract")
}
