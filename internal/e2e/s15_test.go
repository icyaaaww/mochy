//go:build e2e

package e2e

import (
	"testing"

	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// S15: the same server binary, with only the DSN changed, gives S1, S6 and
// S12 the same normalized transcript on SQLite and on PostgreSQL.
func TestS15SameTranscriptOnBothEngines(t *testing.T) {
	t.Parallel()
	matrix.AdminDSN(t)
	for _, sc := range []struct {
		name string
		run  func(*testing.T, engine) *transcript
	}{{"S1", s1}, {"S6", s6}, {"S12", s12}} {
		t.Run(sc.name, func(t *testing.T) {
			got := map[string]string{}
			for _, eng := range []engine{sqliteEngine, pgEngine} {
				t.Run(eng.name, func(t *testing.T) { got[eng.name] = sc.run(t, eng).String() })
			}
			if t.Failed() {
				return
			}
			if got["sqlite"] != got["pg"] {
				t.Fatalf("transcripts differ\n--- sqlite\n%s\n--- pg\n%s", got["sqlite"], got["pg"])
			}
			t.Logf("transcript:\n%s", got["pg"])
		})
	}
}
