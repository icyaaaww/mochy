package norm

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Key kinds that replace the whole value.
const (
	keyPlain = iota
	keyID
	keyTime
	keyDur
	keyHost
	keyBytes // encoded bytes (an image's base64data): kept as is, never text
)

// hostKeys name facts of the host a run happened on, compared lower-case.
var hostKeys = []string{"hostname", "os", "arch", "work_dir", "client_version", "base_url"}

func kindOf(key string) int {
	lower := strings.ToLower(key)
	switch {
	case key == "offset":
		return keyPlain
	case lower == "base64data":
		return keyBytes
	case lower == "fingerprint" || lower == "s3_key":
		// A stored object's key is opaque: the two systems name it
		// differently (owner-scoped or not), and that is not behaviour.
		return keyID
	case slices.Contains(hostKeys, lower):
		return keyHost
	case lower == "id" || lower == "path_end" || lower == "_reply_run" || strings.HasSuffix(key, "Id") || strings.HasSuffix(key, "ID") ||
		strings.HasSuffix(lower, "_id") || strings.HasSuffix(lower, "_ids") || strings.HasSuffix(key, "Ids") ||
		strings.HasSuffix(lower, "uid"):
		return keyID
	case lower == "timestamp" || lower == "ts" || lower == "time" || strings.HasSuffix(lower, "_at") ||
		strings.HasSuffix(key, "At") || strings.HasSuffix(lower, "timestamp"):
		return keyTime
	case strings.Contains(lower, "duration") || strings.Contains(lower, "elapsed") || strings.Contains(lower, "latency") ||
		strings.HasPrefix(lower, "expires_in"):
		return keyDur
	}
	return keyPlain
}

// walkKeys calls f with every string value under a key of kind.
func walkKeys(v any, kind int, f func(string)) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if kindOf(k) == kind {
				eachString(e, f)
			}
			walkKeys(e, kind, f)
		}
	case []any:
		for _, e := range x {
			walkKeys(e, kind, f)
		}
	}
}

func eachString(v any, f func(string)) {
	switch x := v.(type) {
	case string:
		f(x)
	case json.Number:
		f(x.String())
	case []any:
		for _, e := range x {
			eachString(e, f)
		}
	}
}

func (n *Normalizer) walk(key string, v any) any {
	kind := kindOf(key)
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		_, item := x["deliver"]
		for _, k := range sortedKeys(x) {
			if inboxKey(k) || item && k == "id" {
				out[k] = n.inboxValue(x[k])
				continue
			}
			out[k] = n.walk(k, x[k])
		}
		if d, ok := retryDelay(x); ok {
			out["delay_ms"] = d
		}
		if key == "activities" {
			return n.idKeys(out)
		}
		if key == "_content_timing" {
			return n.contentTiming(out)
		}
		return out
	case []any:
		if inboxItems(x) {
			x = byItemID(x)
		}
		if branchEntries(x) {
			x = byCreation(x)
		}
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = n.walk(key, e)
		}
		return out
	case string:
		if x == "" {
			return x
		}
		switch kind {
		case keyID:
			return n.placeholder(x)
		case keyTime:
			return "<ts>"
		case keyDur:
			return "<dur>"
		case keyHost:
			return "<host>"
		case keyBytes:
			return x
		}
		if u, ok := n.signedURL(x); ok {
			return u
		}
		return n.rewrite(sortMeta(x))
	case json.Number:
		switch kind {
		case keyID:
			return n.placeholder(x.String())
		case keyTime:
			return "<ts>"
		case keyDur:
			return "<dur>"
		case keyHost:
			return "<host>"
		}
		return x
	}
	return v
}

// rewrite replaces ids, timestamps and durations embedded in free text.
func (n *Normalizer) rewrite(s string) string {
	tsIdx, durIdx, rtIdx, monthIdx := n.text.SubexpIndex("ts"), n.text.SubexpIndex("dur"), n.text.SubexpIndex("rt"), n.text.SubexpIndex("month")
	hostIdx := n.text.SubexpIndex("host") // -1 when no short host fact was learned
	var b strings.Builder
	last := 0
	for _, m := range n.text.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:m[0]])
		switch {
		case hostIdx >= 0 && m[2*hostIdx] >= 0:
			// Keep the key and quotes, replace the value alone.
			b.WriteString(s[m[0]:m[2*hostIdx]] + "<host>" + s[m[2*hostIdx+1]:m[1]])
		case m[2*tsIdx] >= 0:
			b.WriteString("<ts>")
		case m[2*durIdx] >= 0:
			b.WriteString("<dur>")
		case m[2*monthIdx] >= 0:
			b.WriteString("<month>")
		case m[2*rtIdx] >= 0 && !strings.ContainsAny(s[m[0]:m[1]], "234567"):
			b.WriteString(s[m[0]:m[1]])
		case n.hosts[s[m[0]:m[1]]]:
			b.WriteString("<host>")
		default:
			b.WriteString(n.placeholder(s[m[0]:m[1]]))
		}
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// idKeys renames the ids that key a map (the trees of an activities map,
// the calls of a content timing) to their placeholders. With several the
// numbering follows the raw ids' order, so a scenario that records the
// activity list keeps to one tree.
func (n *Normalizer) idKeys(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for _, k := range sortedKeys(m) {
		out[n.placeholder(k)] = m[k]
	}
	return out
}

// Inbox ids and message ids are separate integer sequences that can hold
// the same number, so an inbox id gets its own numbering: <inbox1>, ….
// An inbox item is the map that carries "deliver".
func inboxKey(key string) bool { return key == "inbox_id" || key == "_inbox_id" }

func (n *Normalizer) inboxValue(v any) any {
	var raw string
	switch x := v.(type) {
	case string:
		raw = x
	case json.Number:
		raw = x.String()
	default:
		return n.walk("id", v)
	}
	if raw == "" {
		return raw
	}
	if p, ok := n.inbox[raw]; ok {
		return p
	}
	p := fmt.Sprintf("<inbox%d>", len(n.inbox)+1)
	n.inbox[raw] = p
	return p
}

// contentTiming is a history message's _content_timing: when its body and
// each tool call's card began and ended, unix milliseconds, the tools
// keyed by call id.
func (n *Normalizer) contentTiming(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			if k != "tools" {
				out[k] = n.contentTiming(e)
				continue
			}
			calls, _ := e.(map[string]any)
			out[k] = n.contentTiming(n.idKeys(calls))
		}
		return out
	case json.Number:
		return "<ts>"
	}
	return v
}
