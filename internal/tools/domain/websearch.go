package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// ToolWebSearch is the web search tool's name, whose long results keep
// their Links JSON whole.
const ToolWebSearch = "WebSearch"

// SearchHit is one link of a WebSearch result, in the JSON the frontend
// card parses (5c7889d web_search.go WebSearchHit).
type SearchHit struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

const (
	linksPrefix  = "Links: "
	searchHeader = "Web search results for query:"
)

// SearchText is the result the model reads for a search (5c7889d
// web_search.go FormatMessage): the query, the hits as one Links JSON
// line, or "No links found." when there are none.
func SearchText(query string, hits []SearchHit) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %q\n\n", searchHeader, query)
	if len(hits) > 0 {
		b.WriteString(linksPrefix)
		b.Write(marshalHits(hits))
		b.WriteString("\n\n")
	} else {
		b.WriteString("No links found.\n\n")
	}
	return strings.TrimSpace(b.String())
}

// marshalHits encodes hits compactly without HTML escaping, as the old
// encoder wrote them. A slice of string fields always encodes, so a
// failure is a bug.
func marshalHits(hits []SearchHit) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(hits); err != nil {
		panic(err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// searchPreview keeps a long search result's Links JSON valid (5c7889d
// output_storage.go searchOutputPreview): the query line cut to 300 bytes,
// then each Links line re-encoded with only the hits that fit whole in
// PreviewBytes, each title cut to 160 bytes and snippet to 200. Other
// lines are left out.
func searchPreview(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if payload, ok := strings.CutPrefix(line, linksPrefix); ok {
			var hits []SearchHit
			if json.Unmarshal([]byte(payload), &hits) != nil {
				continue
			}
			var kept []SearchHit
			for _, h := range hits {
				h.Title, h.Snippet = Preview(h.Title, 160), Preview(h.Snippet, 200)
				candidate := append(append([]SearchHit(nil), kept...), h)
				if b.Len()+len(marshalHits(candidate))+9 > PreviewBytes {
					continue
				}
				kept = candidate
			}
			if len(kept) > 0 {
				b.WriteString(linksPrefix)
				b.Write(marshalHits(kept))
				b.WriteByte('\n')
			}
		} else if strings.HasPrefix(line, searchHeader) {
			b.WriteString(Preview(line, 300))
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
}

// searchSaved is the saved form of a search result: each Links JSON
// indented so Read and Grep can page through it, every field kept; a line
// that is not valid JSON stays as it is (5c7889d formatStoredOutput).
func searchSaved(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if payload, ok := strings.CutPrefix(line, linksPrefix); ok {
			var out bytes.Buffer
			if json.Indent(&out, []byte(payload), "", "  ") == nil {
				lines[i] = linksPrefix + out.String()
			}
		}
	}
	return strings.Join(lines, "\n")
}
