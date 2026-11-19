package storetest

import (
	"testing"

	"github.com/mochyai/mochy/internal/store"
)

func TestSuiteMigrationParity(t *testing.T) {
	CheckMigrationParity(t, []store.Migrations{Migrations()})
}

func TestCaseNamesUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range allCases() {
		if seen[c.name] {
			t.Errorf("duplicate case %q", c.name)
		}
		seen[c.name] = true
	}
}
