package compare

import (
	"fmt"
	"strings"
)

// ApplyIntended returns copies of old and new with what the registry
// describes made equal. First every frame or list element an insertion
// (Intended.inserts) accepts is taken out of new, so what follows it lines
// up. Then, pass by pass, every leaf that differs exactly as an entry says
// is aligned: a leaf only one side has is removed from that side, any other
// is set back to its old value. After each step both copies have their
// <idN> placeholders renumbered by first appearance, so an id that only
// lived in a removed frame, element or leaf does not shift the numbering of
// everything after it; a leaf whose placeholders only lined up after that
// is matched by the next pass. What still differs is for the comparison.
// Both transcripts are normalized ones, as Transcripts takes; neither is
// changed.
func ApplyIntended(registry []Intended, old, new map[string]any) (map[string]any, map[string]any, []Applied) {
	oc, _ := clone(old).(map[string]any)
	nc, _ := clone(new).(map[string]any)
	applied := dropInserted(registry, nc)
	applied = append(applied, dropRemoved(registry, oc)...)
	oc, nc = renumber(oc), renumber(nc)
	for {
		pass := applyPass(registry, oc, nc)
		oc, nc = renumber(oc), renumber(nc)
		if len(pass) == 0 {
			return oc, nc, applied
		}
		applied = append(applied, pass...)
	}
}

// dropInserted takes out of new, in place, what the insertions accept: a
// whole frame is an element of its channel's list, so one walk serves both.
func dropInserted(registry []Intended, new map[string]any) []Applied {
	var applied []Applied
	for _, ch := range channelNames(new) {
		frames := channel(new, ch)
		n := len(frames)
		for _, r := range registry {
			if !r.inserts() || !r.onChannel(ch) {
				continue
			}
			if r.Path == "" {
				accept := func(_ []seg, f any) bool { return r.onType(f) && r.accepts(f) }
				took := func(keys []seg, f any) {
					applied = append(applied, Applied{Rule: r, Channel: ch, Index: keys[0].idx, Old: missing, New: show(f)})
				}
				frames, _ = dropElems(frames, []string{"*"}, nil, accept, took).([]any)
				continue
			}
			for i, f := range frames {
				if !r.onType(f) {
					continue
				}
				accept := func(keys []seg, e any) bool { return r.accepts(e) && (r.Where == nil || r.Where(f, keys)) }
				took := func(keys []seg, e any) {
					applied = append(applied, Applied{Rule: r, Channel: ch, Index: i, Path: pathString(keys), Old: missing, New: show(e)})
				}
				frames[i] = dropElems(f, strings.Split(r.Path, "."), nil, accept, took)
			}
		}
		if len(frames) < n {
			setChannel(new, ch, frames)
		}
	}
	return applied
}

// dropRemoved takes out of old, in place, list elements accepted by rules
// whose New is missing and whose Path ends in ".*". Maps at that path are
// left untouched by dropElems and handled by applyPass.
func dropRemoved(registry []Intended, old map[string]any) []Applied {
	var applied []Applied
	for _, ch := range channelNames(old) {
		frames := channel(old, ch)
		for _, r := range registry {
			if !r.removesListElem() || !r.onChannel(ch) {
				continue
			}
			for i, f := range frames {
				if !r.onType(f) {
					continue
				}
				accept := func(keys []seg, e any) bool { return r.acceptsOld(e) && (r.Where == nil || r.Where(f, keys)) }
				took := func(keys []seg, e any) {
					applied = append(applied, Applied{Rule: r, Channel: ch, Index: i, Path: pathString(keys), Old: show(e), New: missing})
				}
				frames[i] = dropElems(f, strings.Split(r.Path, "."), nil, accept, took)
			}
		}
	}
	return applied
}

// dropElems returns v with the first element of each list at the dotted
// pattern pat that accept takes taken out, calling took with its keys and
// value.
func dropElems(v any, pat []string, prefix []seg, accept func([]seg, any) bool, took func([]seg, any)) any {
	if len(pat) == 0 {
		return v
	}
	at := func(s seg) []seg { return append(append([]seg(nil), prefix...), s) }
	switch x := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(x) {
			if pat[0] == "*" || pat[0] == k {
				x[k] = dropElems(x[k], pat[1:], at(seg{key: k}), accept, took)
			}
		}
	case []any:
		if pat[0] != "*" {
			return v
		}
		if len(pat) > 1 {
			for i, e := range x {
				x[i] = dropElems(e, pat[1:], at(seg{idx: i, list: true}), accept, took)
			}
			return x
		}
		for i, e := range x {
			if keys := at(seg{idx: i, list: true}); accept(keys, e) {
				took(keys, e)
				return append(append(make([]any, 0, len(x)-1), x[:i]...), x[i+1:]...)
			}
		}
	}
	return v
}

func setChannel(t map[string]any, name string, frames []any) {
	group, key, nested := strings.Cut(name, "/")
	if !nested {
		t[group] = frames
		return
	}
	if m, ok := t[group].(map[string]any); ok {
		m[key] = frames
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
