package domain

import (
	"slices"
	"testing"
)

func keyed(t *testing.T, key, name string, window int) *CatalogModel {
	t.Helper()
	m, err := NewCatalogModel(ModelID("id-"+key), alice, name, thinkingCaps)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetClientKey(key); err != nil {
		t.Fatal(err)
	}
	if err := m.SetContextWindow(window); err != nil {
		t.Fatal(err)
	}
	return m
}

func keys(ms []*CatalogModel) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.ClientKey())
	}
	return out
}

// Model row 59: defaults [current] become [current, new-default]; a reset
// orders current, new-default, bound-legacy, priority-only; current takes
// the new name and window and keeps its priority; a custom model with no
// routing is dropped.
func TestPlanCatalogReset(t *testing.T) {
	current := keyed(t, "current", "old name", 1000)
	prio := Priority{Enabled: true, Order: []BindingRef{{"p", "u"}}}
	current.SetPriority(prio)
	legacy := keyed(t, "bound-legacy", "legacy", 0)
	if err := legacy.Bind(ModelBinding{Channel: "p", Upstream: "u"}, alice); err != nil {
		t.Fatal(err)
	}
	onlyPrio := keyed(t, "priority-only", "po", 0)
	onlyPrio.SetPriority(Priority{Order: []BindingRef{{"p", "u"}}})
	bare := keyed(t, "bare", "bare", 0)
	existing := []*CatalogModel{legacy, bare, current, onlyPrio}
	for _, m := range existing {
		m.MarkSaved()
	}

	defaults := []*CatalogModel{keyed(t, "current", "new name", 2000), keyed(t, "new-default", "nd", 0)}
	keep, drop, err := PlanCatalogReset(existing, defaults)
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(keep); !slices.Equal(got, []string{"current", "new-default", "bound-legacy", "priority-only"}) {
		t.Fatalf("keep = %v", got)
	}
	if got := keys(drop); !slices.Equal(got, []string{"bare"}) {
		t.Fatalf("drop = %v", got)
	}
	c := keep[0]
	if c != current || c.Name() != "new name" || c.ContextWindow() != 2000 || !c.Priority().Enabled {
		t.Fatalf("current = %q %d %+v", c.Name(), c.ContextWindow(), c.Priority())
	}
	if keep[1].Version() != 0 {
		t.Fatalf("new default version %d", keep[1].Version())
	}
	again, _, err := PlanCatalogReset(keep, defaults)
	if err != nil || !slices.Equal(keys(again), keys(keep)) {
		t.Fatalf("second reset = %v %v", keys(again), err)
	}
}

// Old model_repo.go Reset re-inserted each default row whole, so an edited
// description of a built-in model returns to the default's.
func TestPlanCatalogResetRestoresDescription(t *testing.T) {
	m := keyed(t, "current", "name", 1000)
	m.SetDescription("edited")
	m.MarkSaved()
	d := keyed(t, "current", "name", 1000)
	d.SetDescription("default text")
	keep, _, err := PlanCatalogReset([]*CatalogModel{m}, []*CatalogModel{d})
	if err != nil {
		t.Fatal(err)
	}
	if len(keep) != 1 || keep[0] != m || m.Description() != "default text" {
		t.Fatalf("after reset: description %q", m.Description())
	}
}
