package web

import "testing"

// A host passes when it is under an allowed domain (any, when none is
// given) and under no blocked one; a subdomain is under its parent, case,
// surrounding space and a leading dot of a domain do not matter, and a
// name that only ends the same way is not under it.
func TestSearchQueryAdmits(t *testing.T) {
	for _, tc := range []struct {
		name             string
		allowed, blocked []string
		host             string
		want             bool
	}{
		{"no filters", nil, nil, "any.example", true},
		{"allowed itself", []string{"go.dev"}, nil, "go.dev", true},
		{"allowed subdomain", []string{"go.dev"}, nil, "pkg.go.dev", true},
		{"not allowed", []string{"go.dev"}, nil, "other.example", false},
		{"same suffix is not a subdomain", []string{"go.dev"}, nil, "notgo.dev", false},
		{"case, space and leading dot", []string{" .Go.Dev "}, nil, "PKG.go.dev", true},
		{"blocked", nil, []string{"spam.example"}, "a.spam.example", false},
		{"blocked wins over allowed", []string{"example"}, []string{"spam.example"}, "spam.example", false},
		{"empty domain matches nothing", []string{""}, nil, "go.dev", false},
		{"no host with a filter", []string{"go.dev"}, nil, "", false},
	} {
		q := SearchQuery{AllowedDomains: tc.allowed, BlockedDomains: tc.blocked}
		if got := q.Admits(tc.host); got != tc.want {
			t.Errorf("%s: Admits(%q) = %v, want %v", tc.name, tc.host, got, tc.want)
		}
	}
}
