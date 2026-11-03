//go:build integration

package secrets

import (
	"bytes"
	"os"
	"testing"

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
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, data) {
		t.Error("testdata/secrets.json differs from the contract repo; run make sync-contract")
	}
}
