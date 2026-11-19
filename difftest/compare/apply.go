package compare

import (
	"fmt"
	"strings"
)

// ApplyIntended returns copies of old and new in which every leaf that
// differs exactly as a registry entry says is made equal: a leaf only one
// side has is removed from that side, any other is set back to its old
// value. After each pass both copies have their <idN> placeholders
// renumbered by first appearance, so an id that only lived in a removed
// leaf does not shift the numbering of everything after it; a leaf whose
// placeholders only lined up after that is matched by the next pass. What
// follows compares what else differs. Both transcripts are normalized
// ones, as Transcripts takes; neither is changed.
func ApplyIntended(registry []Intended, old, new map[string]any) (map[string]any, map[string]any, []Applied) {
	oc, _ := clone(old).(map[string]any)
	nc, _ := clone(new).(map[string]any)
	var applied []Applied
	for {
		pass := applyPass(registry, oc, nc)
		oc, nc = renumber(oc), renumber(nc)
		if len(pass) == 0 {
			return oc, nc, applied
		}
		applied = append(applied, pass...)
	}
}

// applyPass aligns, in place, every leaf a rule matches; an aligned leaf
// no longer differs, so the passes end.
func applyPass(registry []Intended, old, new map[string]any) []Applied {
	var applied []Applied
	for _, ch := range channelNames(old, new) {
		o, n := channel(old, ch), channel(new, ch)
		for i := 0; i < min(len(o), len(n)); i++ {
			applied = append(applied, applyFrame(registry, ch, i, o[i], n[i])...)
		}
	}
	return applied
}

// applyFrame changes the frames old and new in place.
func applyFrame(registry []Intended, ch string, i int, old, new any) []Applied {
	type leaf struct {
		keys []seg
		o, n string
	}
	var leaves []leaf
	diffLeaves(old, new, nil, func(keys []seg, o, n string) { leaves = append(leaves, leaf{keys, o, n}) })
	var out []Applied
	for _, l := range leaves {
		for _, r := range registry {
			if !r.matches(ch, old, new, l.keys, l.o, l.n) || !align(old, new, l.keys, l.o, l.n) {
				continue
			}
			out = append(out, Applied{Rule: r, Channel: ch, Index: i, Path: pathString(l.keys), Old: l.o, New: l.n})
			break
		}
	}
	return out
}

// align makes the leaf at keys equal on both frames. It reports false
// when it cannot: a list element missing on one side.
func align(old, new any, keys []seg, o, n string) bool {
	switch {
	case o == missing:
		return remove(new, keys)
	case n == missing:
		return remove(old, keys)
	}
	v, _ := lookup(old, keys)
	return put(new, keys, clone(v))
}

// seg is one step of a leaf path: a map key or a list index.
type seg struct {
	key  string
	idx  int
	list bool
}

func pathString(keys []seg) string {
	var b strings.Builder
	for _, k := range keys {
		if k.list {
			fmt.Fprintf(&b, "[%d]", k.idx)
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(k.key)
	}
	return b.String()
}

// diffLeaves calls f for every leaf at which a and b differ, a leaf being
// a scalar or a value only one side has.
func diffLeaves(a, b any, prefix []seg, f func(keys []seg, o, n string)) {
	at := func(s seg) []seg { return append(append([]seg(nil), prefix...), s) }
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		for _, k := range unionKeys(am, bm) {
			av, ain := am[k]
			bv, bin := bm[k]
			switch {
			case !ain:
				f(at(seg{key: k}), missing, show(bv))
			case !bin:
				f(at(seg{key: k}), show(av), missing)
			default:
				diffLeaves(av, bv, at(seg{key: k}), f)
			}
		}
		return
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok {
		for i := 0; i < max(len(al), len(bl)); i++ {
			switch {
			case i >= len(bl):
				f(at(seg{idx: i, list: true}), show(al[i]), missing)
			case i >= len(al):
				f(at(seg{idx: i, list: true}), missing, show(bl[i]))
			default:
				diffLeaves(al[i], bl[i], at(seg{idx: i, list: true}), f)
			}
		}
		return
	}
	if sa, sb := show(a), show(b); sa != sb {
		f(prefix, sa, sb)
	}
}
