package domain

import "testing"

func TestMatchUpstreamUsesOnlyUniqueWholeWords(t *testing.T) {
	m := NewModelMatcher()
	m.Add("alpha-5.5", "Alpha Five")
	m.Add("alias", "Alpha 5.5")
	m.Add("dup-2", "Shared Name")
	m.Add("dup_2", "Shared Name")
	m.Add("fallback", "Dup 2")
	for _, tc := range []struct {
		id, want string
		found    bool
	}{
		{"alpha-5.5", "alpha-5.5", true},
		{"org/sub/ALPHA5_5-latest:free", "alpha-5.5", true},
		{"Alpha_5-5@20261214", "alpha-5.5", true},
		{"alpha-5-5-2026-12-14", "alpha-5.5", true},
		{"alpha-five", "alpha-5.5", true},
		{"dup_2", "dup_2", true},
		{"DUP2", "", true},
		{"shared-name", "", true},
		{"alpha-5.5-mini", "", false},
		{"alpha-5.5-preview", "", false},
		{"alpha-5.5:thinking", "", false},
		{"alpha-5.5-1214", "", false},
		{"alpha-5", "", false},
		{"5.5-alpha", "", false},
		{"alpha-55", "", false},
		{"---", "", false},
	} {
		if got, found := m.Match(tc.id); got != tc.want || found != tc.found {
			t.Errorf("%q = %q, %v; want %q, %v", tc.id, got, found, tc.want, tc.found)
		}
	}
}
