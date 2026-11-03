//go:build integration

package lifecycletest_test

import (
	"os"
	"testing"

	"github.com/AndreiD108/d108-go/contracttest"
	"github.com/AndreiD108/d108-go/internal/itest"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestLinesPassLogcheck(t *testing.T) {
	itest.Test(t, "logcheck on PATH")
	var lines [][]byte
	for _, run := range runs {
		for _, res := range run(t) {
			lines = append(lines, res.Lines...)
		}
	}
	contracttest.Check(t, lines)
}
