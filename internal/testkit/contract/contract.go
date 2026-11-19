// Package contract is what the contract suites share about optional
// capabilities: a provider that lacks one says so, with the reason, and a
// suite never skips a check because a hook was simply left out.
package contract

import (
	"slices"
	"testing"
)

// NotApplicable maps a capability of a suite (its hook or capability
// name) to why the provider does not have it.
type NotApplicable map[string]string

// Has reports whether the provider has capability name; present is what
// the suite sees (a hook set, an interface implemented). A capability the
// provider lacks must be declared with a reason, and one it has must not
// be: either mismatch fails the test, so a hook left out cannot pass as a
// skipped check and a stale declaration cannot outlive the capability. A
// declared absence is logged, so a verbose run shows every check left out.
func (na NotApplicable) Has(t testing.TB, name string, present bool) bool {
	t.Helper()
	if !na.check(t, name, present) {
		t.Logf("%s not applicable: %s", name, na[name])
	}
	return present
}

// Need skips the case when the provider lacks capability name, with the
// declared reason; Has's rules apply.
func (na NotApplicable) Need(t testing.TB, name string, present bool) {
	t.Helper()
	if !na.check(t, name, present) {
		t.Skipf("%s not applicable: %s", name, na[name])
	}
}

func (na NotApplicable) check(t testing.TB, name string, present bool) bool {
	t.Helper()
	why, declared := na[name]
	switch {
	case present && declared:
		t.Fatalf("provider has %s but declares it not applicable (%q); remove the declaration", name, why)
	case !present && !declared:
		t.Fatalf("provider lacks %s and does not declare it not applicable; provide it or say why not", name)
	case declared && why == "":
		t.Fatalf("provider declares %s not applicable without a reason", name)
	}
	return present
}

// Known fails the test for a declared name the suite does not know, so a
// typo or a capability the suite dropped does not linger.
func (na NotApplicable) Known(t testing.TB, names ...string) {
	t.Helper()
	for name := range na {
		if !slices.Contains(names, name) {
			t.Fatalf("not-applicable declaration %q names no capability of this suite (%v)", name, names)
		}
	}
}
