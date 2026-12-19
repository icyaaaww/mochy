package compare

import (
	"strings"
)

// PairTools returns copies of two normalized transcripts in which the tools
// of each pair of upstream requests (same lane, same index) become
// {"order": the names both sides offer, in this side's order, joined by
// ", "; "defs": each definition by name}. A tool one side lacks is then one
// defs.<name> leaf, a changed definition a leaf under it, and an order
// change among the tools both offer the one order leaf, instead of every
// list index after the first difference. A pair where neither side has
// tools is left alone. Neither input is changed.
func PairTools(old, new map[string]any) (map[string]any, map[string]any) {
	oc, _ := clone(old).(map[string]any)
	nc, _ := clone(new).(map[string]any)
	for _, ch := range channelNames(oc, nc) {
		if !strings.HasPrefix(ch, "upstream/") {
			continue
		}
		o, n := channel(oc, ch), channel(nc, ch)
		for i := 0; i < min(len(o), len(n)); i++ {
			pairFrame(o[i], n[i])
		}
	}
	return oc, nc
}

func pairFrame(old, new any) {
	om, _ := old.(map[string]any)
	nm, _ := new.(map[string]any)
	if om == nil || nm == nil {
		return
	}
	ol, _ := om["tools"].([]any)
	nl, _ := nm["tools"].([]any)
	if len(ol) == 0 && len(nl) == 0 {
		return
	}
	odefs, ndefs := toolDefs(ol), toolDefs(nl)
	// Pair renamed definitions by key without changing the name leaf.
	// The exact old/new names still have to match the intended rule.
	var renamed bool
	if odefs["TodoWrite"] != nil && odefs["update_plan"] == nil && ndefs["TodoWrite"] == nil && ndefs["update_plan"] != nil {
		ndefs["TodoWrite"] = ndefs["update_plan"]
		delete(ndefs, "update_plan")
		renamed = true
	}
	om["tools"] = map[string]any{"order": sharedOrder(ol, ndefs, false), "defs": odefs}
	nm["tools"] = map[string]any{"order": sharedOrder(nl, odefs, renamed), "defs": ndefs}
}

func toolDefs(list []any) map[string]any {
	defs := make(map[string]any, len(list))
	for _, t := range list {
		if m, ok := t.(map[string]any); ok {
			defs[toolName(m)] = m
		}
	}
	return defs
}

func sharedOrder(list []any, other map[string]any, renamed bool) string {
	var names []string
	for _, t := range list {
		m, _ := t.(map[string]any)
		name := toolName(m)
		if renamed && name == "update_plan" {
			name = "TodoWrite"
		}
		if other[name] != nil {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

func toolName(m map[string]any) string {
	s, _ := m["name"].(string)
	return s
}
