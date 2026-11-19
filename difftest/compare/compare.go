// Package compare matches two normalized transcripts frame by frame per
// channel: the HTTP responses in step order, the step outcomes, each SSE
// stream and each upstream lane. Interleaving across channels is not
// compared, and neither are probes.
package compare

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Diff is one frame that differs. A missing frame has New "<missing>", an
// extra one Old "<missing>".
type Diff struct {
	Channel string `json:"channel"`
	Index   int    `json:"index"`
	Path    string `json:"path"`
	Old     string `json:"old"`
	New     string `json:"new"`
}

func (d Diff) String() string {
	return fmt.Sprintf("%s[%d] %s: old %s, new %s", d.Channel, d.Index, d.Path, d.Old, d.New)
}

const missing = "<missing>"

// Transcripts compares two normalized transcripts (norm.Transcript output).
func Transcripts(old, new map[string]any) []Diff {
	var out []Diff
	for _, ch := range channelNames(old, new) {
		out = append(out, frames(ch, channel(old, ch), channel(new, ch))...)
	}
	return out
}

// Report is "consistent" or one line per difference.
func Report(diffs []Diff) string {
	if len(diffs) == 0 {
		return "consistent"
	}
	lines := make([]string, len(diffs))
	for i, d := range diffs {
		lines[i] = d.String()
	}
	return strings.Join(lines, "\n")
}

// channelNames lists http, steps, streams/<name> and upstream/<lane>.
func channelNames(ts ...map[string]any) []string {
	set := map[string]bool{"http": true, "steps": true}
	for _, t := range ts {
		for _, group := range []string{"streams", "upstream"} {
			m, _ := t[group].(map[string]any)
			for k := range m {
				set[group+"/"+k] = true
			}
		}
	}
	names := make([]string, 0, len(set))
	for k := range set {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func channel(t map[string]any, name string) []any {
	group, key, nested := strings.Cut(name, "/")
	if !nested {
		l, _ := t[group].([]any)
		return l
	}
	m, _ := t[group].(map[string]any)
	l, _ := m[key].([]any)
	return l
}

func frames(ch string, old, new []any) []Diff {
	var out []Diff
	for i := 0; i < max(len(old), len(new)); i++ {
		switch {
		case i >= len(new):
			out = append(out, Diff{Channel: ch, Index: i, Path: "", Old: show(old[i]), New: missing})
		case i >= len(old):
			out = append(out, Diff{Channel: ch, Index: i, Path: "", Old: missing, New: show(new[i])})
		default:
			if path, o, n, differ := first("", old[i], new[i]); differ {
				out = append(out, Diff{Channel: ch, Index: i, Path: path, Old: o, New: n})
			}
		}
	}
	return out
}

// first finds the first differing leaf in key order.
func first(path string, a, b any) (string, string, string, bool) {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		keys := map[string]bool{}
		for k := range am {
			keys[k] = true
		}
		for k := range bm {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			av, ain := am[k]
			bv, bin := bm[k]
			switch {
			case !ain:
				return join(path, k), missing, show(bv), true
			case !bin:
				return join(path, k), show(av), missing, true
			}
			if p, o, n, d := first(join(path, k), av, bv); d {
				return p, o, n, true
			}
		}
		return "", "", "", false
	}
	al, aok := a.([]any)
	bl, bok := b.([]any)
	if aok && bok {
		for i := 0; i < max(len(al), len(bl)); i++ {
			p := fmt.Sprintf("%s[%d]", path, i)
			switch {
			case i >= len(bl):
				return p, show(al[i]), missing, true
			case i >= len(al):
				return p, missing, show(bl[i]), true
			}
			if p, o, n, d := first(p, al[i], bl[i]); d {
				return p, o, n, true
			}
		}
		return "", "", "", false
	}
	if sa, sb := show(a), show(b); sa != sb {
		return path, sa, sb, true
	}
	return "", "", "", false
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
