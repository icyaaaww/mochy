//go:build e2e

package e2e

import (
	"testing"

	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// S15: the same server binary, with only the DSN changed, gives S1, S6 and
// S12 the same normalized transcript on SQLite and on PostgreSQL. The SQLite
// leg always runs; the PostgreSQL leg and cross-engine comparison run when
// TEST_DATABASE_DSN is set (and fail when MOCHY_REQUIRE_PG=1 without a DSN).
func TestS15SameTranscriptOnBothEngines(t *testing.T) {
	t.Parallel()
	for _, sc := range []struct {
		name string
		run  func(*testing.T, engine) *transcript
	}{{"S1", s1}, {"S6", s6}, {"S12", s12}} {
		t.Run(sc.name, func(t *testing.T) {
			var sqliteTr, pgTr string
			t.Run("sqlite", func(t *testing.T) { sqliteTr = sc.run(t, sqliteEngine).String() })
			var pgRan bool
			t.Run("pg", func(t *testing.T) {
				matrix.AdminDSN(t)
				pgTr = sc.run(t, pgEngine).String()
				pgRan = true
			})
			if !pgRan || t.Failed() {
				return
			}
			if sqliteTr != pgTr {
				t.Fatalf("transcripts differ\n--- sqlite\n%s\n--- pg\n%s", sqliteTr, pgTr)
			}
			t.Logf("transcript:\n%s", pgTr)
		})
	}
}
