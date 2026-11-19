package domain

import (
	"cmp"
	"math"
	"slices"
)

// TryOrder returns the bindings in the order resolution tries them. order
// is the owner's global channel order; channels it does not place come
// after the placed ones. Ties keep the binding index. With the model's
// priority enabled, the bindings it lists come first in list order
// (entries naming no binding are skipped) and the rest follow.
func (m *CatalogModel) TryOrder(order []ChannelID) []ModelBinding {
	rank := func(ch ChannelID) int {
		if i := slices.Index(order, ch); i >= 0 {
			return i
		}
		return len(order)
	}
	rest := slices.Clone(m.bindings)
	slices.SortStableFunc(rest, func(a, b ModelBinding) int { return cmp.Compare(rank(a.Channel), rank(b.Channel)) })
	if !m.priority.Enabled || len(m.priority.Order) == 0 {
		return rest
	}
	var first []ModelBinding
	for _, ref := range m.priority.Order {
		i := slices.IndexFunc(rest, func(b ModelBinding) bool { return b.Ref() == ref })
		if i < 0 {
			continue
		}
		first = append(first, rest[i])
		rest = slices.Delete(rest, i, i+1)
	}
	return append(first, rest...)
}

// WithSystem merges system, the deployment's own bindings of a model in
// their configured order, into ordered, the model's bindings in TryOrder
// under order: a system binding goes right before the first of ordered
// whose channel order places after it, and after all of them when order
// does not place its channel. ordered keeps its own order, the model's
// priority included, and system bindings are ranked among themselves by
// where order places them, then by configuration (old mergeByRank).
func WithSystem(ordered, system []ModelBinding, order []ChannelID) []ModelBinding {
	if len(system) == 0 {
		return ordered
	}
	rank := func(ch ChannelID, unplaced int) int {
		if i := slices.Index(order, ch); i >= 0 {
			return i
		}
		return unplaced
	}
	sys := slices.Clone(system)
	slices.SortStableFunc(sys, func(a, b ModelBinding) int {
		return cmp.Compare(rank(a.Channel, math.MaxInt), rank(b.Channel, math.MaxInt))
	})
	out := make([]ModelBinding, 0, len(ordered)+len(sys))
	for len(ordered) > 0 && len(sys) > 0 {
		if rank(ordered[0].Channel, len(order)) <= rank(sys[0].Channel, math.MaxInt) {
			out, ordered = append(out, ordered[0]), ordered[1:]
		} else {
			out, sys = append(out, sys[0]), sys[1:]
		}
	}
	return append(append(out, ordered...), sys...)
}

// CheckPermutation reports whether got lists exactly the ids of want, each
// once, in any order.
func CheckPermutation[T comparable](want, got []T) bool {
	if len(want) != len(got) {
		return false
	}
	for i, id := range got {
		if !slices.Contains(want, id) || slices.Contains(got[:i], id) {
			return false
		}
	}
	return true
}
