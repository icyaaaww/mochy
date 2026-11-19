// Package norm rewrites a recorded transcript so two runs compare equal when
// they differ only in ids, timestamps and durations. Ids become <id1>,
// <id2>… by first appearance, consistently across every stream; event type,
// order, codes, text, status and business fields are kept, and so are SSE
// offsets, which are part of the resume contract. Facts of the host the run
// happened on (hostname, os, arch, client version) and channel base URLs
// become <host>, in text too; a short one ("Mac") only as a host key's
// value in embedded JSON. A month as "June 2026" becomes <month>: the web search
// tool's description names the current one. A signed URL keeps scheme and
// path and drops its query;
// an activity version becomes its rank among the tree's versions. An
// image's base64data is bytes, not text, and is kept as is.
package norm

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	uuidRE      = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`
	prefixHexRE = `\b[a-z]+_(?:` + uuidRE + `|[0-9a-f]{8,})\b` // msg_<uuid> is one id
	tsRE        = `\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?`
	durRE       = `\b\d+\.\d+ ?(?:ms|s|seconds)\b`
	// randTextRE is crypto/rand.Text, which the new server names objects with; rewrite
	// takes only a match with a digit, so an upper-case word stays.
	randTextRE = `\b[A-Z2-7]{26}\b`
	monthRE    = `\b(?:January|February|March|April|May|June|July|August|September|October|November|December) \d{4}\b`
)

// Normalizer carries the placeholder numbering across the values it walks.
type Normalizer struct {
	ids   map[string]string
	inbox map[string]string // inbox ids, numbered apart from ids
	known map[string]bool   // ids seen under id keys
	hosts map[string]bool   // host facts seen under host keys
	text  *regexp.Regexp
}

// New returns a Normalizer with no ids assigned yet.
func New() *Normalizer {
	return &Normalizer{ids: map[string]string{}, inbox: map[string]string{}, known: map[string]bool{}, hosts: map[string]bool{}}
}

// Learn records every id-like value in v, so the same id embedded in text
// later becomes the same placeholder. Pure numbers are not learned: as
// substrings of text they would also match unrelated digits.
func (n *Normalizer) Learn(v any) {
	walkKeys(decode(v), keyID, func(s string) {
		if len(s) >= 6 && strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
			n.known[s] = true
		}
	})
	walkKeys(decode(v), keyHost, func(s string) {
		if s != "" {
			n.hosts[s] = true
		}
	})
	n.text = nil
}

// Value returns a normalized copy of v as generic JSON.
func (n *Normalizer) Value(v any) any {
	if n.text == nil {
		n.compile()
	}
	return n.walk("", decode(v))
}

// Compared are the channels compare reads, in numbering order.
var Compared = []string{"http", "steps", "streams", "upstream"}

// Transcript ranks activity versions per tree, then normalizes the
// compared channels first, so their numbering does not depend on what is
// only kept for the record (probes, side calls), then everything else.
func Transcript(v any) map[string]any {
	m, _ := decode(v).(map[string]any)
	rankVersions(m)
	n := New()
	n.Learn(m)
	out := map[string]any{}
	for _, k := range Compared {
		if e, ok := m[k]; ok {
			out[k] = n.Value(e)
		}
	}
	for _, k := range sortedKeys(m) {
		if _, done := out[k]; !done {
			out[k] = n.Value(m[k])
		}
	}
	return out
}

func (n *Normalizer) compile() {
	known := make([]string, 0, len(n.known)+len(n.hosts))
	for k := range n.known {
		known = append(known, k)
	}
	var short []string
	for k := range n.hosts {
		if len(k) >= minHostInText {
			known = append(known, k)
		} else {
			short = append(short, regexp.QuoteMeta(k))
		}
	}
	sort.Slice(known, func(i, j int) bool {
		return len(known[i]) > len(known[j]) || len(known[i]) == len(known[j]) && known[i] < known[j]
	})
	// Whole-token shapes first: alternation is leftmost-first, so a short
	// known id must not match the head of a longer uuid.
	alts := []string{uuidRE, prefixHexRE, "(?P<ts>" + tsRE + ")", "(?P<dur>" + durRE + ")", "(?P<rt>" + randTextRE + ")", "(?P<month>" + monthRE + ")"}
	if len(short) > 0 {
		// A host key of embedded JSON, then the whole quoted value.
		sort.Strings(short)
		key := `(?i:"(?:` + strings.Join(hostKeys, "|") + `)"\s*:\s*)`
		alts = append([]string{key + `"(?P<host>` + strings.Join(short, "|") + `)"`}, alts...)
	}
	for _, k := range known {
		alts = append(alts, regexp.QuoteMeta(k))
	}
	n.text = regexp.MustCompile(strings.Join(alts, "|"))
}

// minHostInText is the shortest host fact replaced wherever it appears in
// text. A shorter one ("Mac", "arm", "sh") is also a common word, so it is
// replaced only as the whole string value of a host key in embedded JSON,
// as in an environment's info: `"hostname":"Mac"`.
const minHostInText = 5

func (n *Normalizer) placeholder(id string) string {
	if p, ok := n.ids[id]; ok {
		return p
	}
	p := fmt.Sprintf("<id%d>", len(n.ids)+1)
	n.ids[id] = p
	return p
}

// decode turns any value into generic JSON with numbers kept exact.
func decode(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("<unencodable %T>", v)
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var out any
	_ = d.Decode(&out)
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
