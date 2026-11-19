package compare

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
)

func unionKeys(a, b map[string]any) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// globMatch matches dotted pattern parts against a leaf path: "*" is one
// key or index, "**" any run of them, any other part a map key.
func globMatch(pat []string, keys []seg) bool {
	if len(pat) == 0 {
		return len(keys) == 0
	}
	if pat[0] == "**" {
		return globMatch(pat[1:], keys) || len(keys) > 0 && globMatch(pat, keys[1:])
	}
	if len(keys) == 0 {
		return false
	}
	if pat[0] != "*" && (keys[0].list || keys[0].key != pat[0]) {
		return false
	}
	return globMatch(pat[1:], keys[1:])
}

// lookup returns the value at keys under v.
func lookup(v any, keys []seg) (any, bool) {
	for _, k := range keys {
		switch c := v.(type) {
		case map[string]any:
			if k.list {
				return nil, false
			}
			var ok bool
			if v, ok = c[k.key]; !ok {
				return nil, false
			}
		case []any:
			if !k.list || k.idx >= len(c) {
				return nil, false
			}
			v = c[k.idx]
		default:
			return nil, false
		}
	}
	return v, true
}

// put sets the existing or new map entry, or the existing list element, at
// keys under v.
func put(v any, keys []seg, x any) bool {
	parent, ok := lookup(v, keys[:len(keys)-1])
	if !ok {
		return false
	}
	last := keys[len(keys)-1]
	switch c := parent.(type) {
	case map[string]any:
		if !last.list {
			c[last.key] = x
			return true
		}
	case []any:
		if last.list && last.idx < len(c) {
			c[last.idx] = x
			return true
		}
	}
	return false
}

// remove deletes the map entry at keys under v; a list element cannot be
// removed without moving the ones after it.
func remove(v any, keys []seg) bool {
	parent, ok := lookup(v, keys[:len(keys)-1])
	m, isMap := parent.(map[string]any)
	last := keys[len(keys)-1]
	if !ok || !isMap || last.list {
		return false
	}
	delete(m, last.key)
	return true
}

func clone(v any) any {
	switch v := v.(type) {
	case map[string]any:
		c := make(map[string]any, len(v))
		for k, e := range v {
			c[k] = clone(e)
		}
		return c
	case []any:
		c := make([]any, len(v))
		for i, e := range v {
			c[i] = clone(e)
		}
		return c
	}
	return v
}

var idRE = regexp.MustCompile(`<id(\d+)>`)

// renumber rewrites every <idN> placeholder in t, in keys and in text, to
// its rank by first appearance, walking the compared channels first (as
// norm.Transcript numbers them) and map keys in natural order. Two
// transcripts that differ only in which placeholder numbers they use come
// out equal; the rewrite is one-to-one, so it hides no other difference.
func renumber(t map[string]any) map[string]any {
	ids := map[string]string{}
	see := func(s string) {
		for _, m := range idRE.FindAllString(s, -1) {
			if _, ok := ids[m]; !ok {
				ids[m] = fmt.Sprintf("<id%d>", len(ids)+1)
			}
		}
	}
	order := channelOrder(t)
	for _, k := range order {
		visit(t[k], see)
	}
	rename := func(s string) string { return idRE.ReplaceAllStringFunc(s, func(m string) string { return ids[m] }) }
	out := make(map[string]any, len(t))
	for _, k := range order {
		out[k] = rewrite(t[k], rename)
	}
	return out
}

// channelOrder is http, steps, streams, upstream, then the other keys.
func channelOrder(t map[string]any) []string {
	var keys []string
	first := map[string]bool{}
	for _, k := range []string{"http", "steps", "streams", "upstream"} {
		first[k] = true
		if _, ok := t[k]; ok {
			keys = append(keys, k)
		}
	}
	rest := make([]string, 0, len(t))
	for k := range t {
		if !first[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

func visit(v any, see func(string)) {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return natKey(keys[i]) < natKey(keys[j]) })
		for _, k := range keys {
			see(k)
			visit(x[k], see)
		}
	case []any:
		for _, e := range x {
			visit(e, see)
		}
	case string:
		see(x)
	}
}

func rewrite(v any, rename func(string) string) any {
	switch x := v.(type) {
	case map[string]any:
		c := make(map[string]any, len(x))
		for k, e := range x {
			c[rename(k)] = rewrite(e, rename)
		}
		return c
	case []any:
		c := make([]any, len(x))
		for i, e := range x {
			c[i] = rewrite(e, rename)
		}
		return c
	case string:
		return rename(x)
	}
	return v
}

// natKey pads placeholder numbers so <id9> sorts before <id10>; the order
// of two placeholders then follows their numbers on either side.
func natKey(k string) string {
	return idRE.ReplaceAllStringFunc(k, func(m string) string {
		n, _ := strconv.Atoi(idRE.FindStringSubmatch(m)[1])
		return fmt.Sprintf("<id%012d>", n)
	})
}
