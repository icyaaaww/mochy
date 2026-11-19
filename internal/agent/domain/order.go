package domain

import (
	"cmp"
	"fmt"
	"slices"
)

// CheckOrder accepts order only when it names each of current exactly once.
// An empty order is refused even for an owner with no presets: a reorder
// with nothing in it is a client bug, not a no-op.
func CheckOrder(current, order []PresetID) error {
	if len(order) == 0 || len(order) != len(current) {
		return ErrInvalidOrder
	}
	want := make(map[PresetID]bool, len(current))
	for _, id := range current {
		want[id] = true
	}
	seen := make(map[PresetID]bool, len(order))
	for _, id := range order {
		if !want[id] || seen[id] {
			return fmt.Errorf("%w: %q", ErrInvalidOrder, id)
		}
		seen[id] = true
	}
	return nil
}

// SortPresets orders user presets as the list shows them: by position, then
// name, then id, so presets created before any reorder keep a stable order.
func SortPresets(ps []Preset) {
	slices.SortFunc(ps, func(a, b Preset) int {
		return cmp.Or(cmp.Compare(a.pos, b.pos),
			cmp.Compare(a.s.Spec.Name, b.s.Spec.Name), cmp.Compare(a.s.ID, b.s.ID))
	})
}
