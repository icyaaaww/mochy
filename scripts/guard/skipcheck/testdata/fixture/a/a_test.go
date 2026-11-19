// Package a is skipcheck's fixture: tests that pass, skip and, when
// FIXTURE_FAIL is set, fail, run through a real go test -json.
package a

import (
	"os"
	"testing"
)

func TestPasses(t *testing.T) { t.Log("passing output stays quiet") }

func TestSkips(t *testing.T) { t.Skip("no widget on this machine") }

func TestParent(t *testing.T) {
	t.Run("skipped sub", func(t *testing.T) { t.Skip("sub has no widget either") })
	t.Run("ran", func(t *testing.T) {})
}

func TestFails(t *testing.T) {
	if os.Getenv("FIXTURE_FAIL") == "" {
		return
	}
	t.Log("the failing test's own output")
	t.Fatal("failed on purpose")
}
