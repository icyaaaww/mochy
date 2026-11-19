package drive

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/mochyai/difftest/scenario"
)

var varRE = regexp.MustCompile(`\{\{([A-Za-z0-9_]+)\}\}`)

// vars are the values steps captured, as text.
type vars map[string]string

// expand replaces {{name}}; an unknown name stays visible in the result.
func (v vars) expand(s string) string {
	return varRE.ReplaceAllStringFunc(s, func(m string) string {
		if val, ok := v[varRE.FindStringSubmatch(m)[1]]; ok {
			return val
		}
		return m
	})
}

// expandAny expands every string inside a JSON-like value.
func (v vars) expandAny(x any) any {
	switch t := x.(type) {
	case string:
		return v.expand(t)
	case scenario.JSON:
		if raw := v[string(t)]; raw != "" {
			return json.RawMessage(raw)
		}
		return nil
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = v.expandAny(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = v.expandAny(e)
		}
		return out
	}
	return x
}

// save stores the values at the given paths of doc; a path may name
// variables. A list or object is stored as JSON.
func (v vars) save(doc any, paths map[string]string) {
	for name, path := range paths {
		val, ok := lookup(doc, v.expand(path))
		if !ok {
			continue
		}
		switch val.(type) {
		case []any, map[string]any:
			raw, _ := json.Marshal(val)
			v[name] = string(raw)
		default:
			v[name] = text(val)
		}
	}
}

var segRE = regexp.MustCompile(`^([^\[]*)(?:\[([A-Za-z0-9_]+)=([^\]]*)\])?$`)

// lookup walks a dotted path. A segment may be a list index,
// name[key=value] to pick the first list element whose key has that value,
// or * to take the rest of the path in every element of a list.
func lookup(doc any, path string) (any, bool) {
	cur := doc
	segs := strings.Split(path, ".")
	for i, seg := range segs {
		if seg == "*" {
			list, ok := cur.([]any)
			if !ok {
				return nil, false
			}
			out := []any{}
			for _, e := range list {
				if val, ok := lookup(e, strings.Join(segs[i+1:], ".")); ok {
					out = append(out, val)
				}
			}
			return out, true
		}
		m := segRE.FindStringSubmatch(seg)
		if m == nil {
			return nil, false
		}
		if m[1] != "" {
			var ok bool
			if cur, ok = step(cur, m[1]); !ok {
				return nil, false
			}
		}
		if m[2] != "" {
			list, _ := cur.([]any)
			found := false
			for _, e := range list {
				if val, ok := step(e, m[2]); ok && text(val) == m[3] {
					cur, found = e, true
					break
				}
			}
			if !found {
				return nil, false
			}
		}
	}
	return cur, true
}

func step(cur any, key string) (any, bool) {
	switch t := cur.(type) {
	case map[string]any:
		v, ok := t[key]
		return v, ok
	case []any:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= len(t) {
			return nil, false
		}
		return t[i], true
	}
	return nil, false
}

func text(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}
