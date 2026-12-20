package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// Port of web_test.go TestWebSearchOutputFormatMessage and
// firecrawl_test.go TestFirecrawlSearchFormatsHits: the query line, the
// hits as one Links JSON line, "No links found." for none.
func TestSearchText(t *testing.T) {
	got := SearchText("q <b>", []SearchHit{{Title: "T&C", URL: "https://e.com/?a=1&b=2", Snippet: "s"}, {Title: "U", URL: "https://u.com"}})
	want := `Web search results for query: "q <b>"` + "\n\n" +
		`Links: [{"title":"T&C","url":"https://e.com/?a=1&b=2","snippet":"s"},{"title":"U","url":"https://u.com"}]`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := SearchText("q", nil); got != "Web search results for query: \"q\"\n\nNo links found." {
		t.Fatalf("no hits: %q", got)
	}
}

// Port of output_storage_test.go TestSearchPreviewPreservesJSON: a long
// result's preview is valid UTF-8 within PreviewBytes, and its Links JSON
// still parses with every hit, each cut to fit.
func TestSearchPreviewPreservesJSON(t *testing.T) {
	text := SearchText("中文查询", []SearchHit{
		{Title: "标题", URL: "https://example.com/one", Snippet: strings.Repeat("片段", 10000)},
		{Title: "二", URL: "https://example.com/two", Snippet: strings.Repeat("内容", 10000)},
	})
	s := ShapeText(ToolWebSearch, text, "attachment:/n1/0")
	preview := s.Text[:strings.Index(s.Text, "\n\n<persisted-output>")]
	body := strings.TrimPrefix(preview, "[Partial preview only; content and result entries may be omitted.]\n")
	if !utf8.ValidString(body) || len(body) > PreviewBytes || body == preview {
		t.Fatalf("preview %d bytes, valid %v:\n%s", len(body), utf8.ValidString(body), preview)
	}
	lines := strings.Split(body, "\n")
	if lines[0] != `Web search results for query: "中文查询"` || len(lines) != 2 {
		t.Fatalf("lines %q", lines)
	}
	var hits []SearchHit
	if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[1], linksPrefix)), &hits); err != nil ||
		len(hits) != 2 || hits[1].URL != "https://example.com/two" || len(hits[0].Snippet) > 200 || !utf8.ValidString(hits[0].Snippet) {
		t.Fatalf("hits %+v err %v", hits, err)
	}
	if got := searchPreview(text); got != body {
		t.Fatalf("unsaved and saved previews differ")
	}
	if u := UnsavedText(ToolWebSearch, text, UnsavedNoWorld); !strings.Contains(u, body) {
		t.Fatalf("unsaved preview lacks the hits:\n%s", u)
	}
}

// A hit too long to fit is left out and the next one still tried; a
// result whose hits fit none previews only the query.
func TestSearchPreviewSkipsWhatDoesNotFit(t *testing.T) {
	long := strings.Repeat("u", PreviewBytes)
	text := SearchText("q", []SearchHit{{Title: "a", URL: "https://a"}, {Title: "b", URL: "https://b/" + long}, {Title: "c", URL: "https://c"}})
	if got := searchPreview(text); got != "Web search results for query: \"q\"\n"+`Links: [{"title":"a","url":"https://a"},{"title":"c","url":"https://c"}]` {
		t.Fatalf("got %q", got)
	}
	if got := searchPreview(SearchText("q", []SearchHit{{URL: long}})); got != `Web search results for query: "q"` {
		t.Fatalf("got %q", got)
	}
}

// Port of output_storage_test.go
// TestSearchStoredJSONReadableWithoutChangingPreview: the saved copy
// indents the Links JSON, one field per line, with every hit and field
// kept; the preview stays compact; text that is not a Links JSON line and
// results of other tools are saved as they came.
func TestSearchSavedIndentsJSON(t *testing.T) {
	hits := make([]SearchHit, 10)
	for i := range hits {
		hits[i] = SearchHit{Title: fmt.Sprint(i), URL: fmt.Sprintf("https://example.com/%d", i), Snippet: strings.Repeat("文", 2100)}
	}
	hits[9].Snippet += "SEARCH_TAIL_81fa"
	raw := SearchText("fixture", hits)
	s := ShapeText(ToolWebSearch, raw, "attachment:/n1/0")
	if s.Saved != searchSaved(raw) || len(s.Saved) <= len(raw) || s.Spill.Bytes != int64(len(s.Saved)) {
		t.Fatalf("saved %d bytes of %d", len(s.Saved), len(raw))
	}
	if !strings.Contains(s.Text, "Complete tool result saved") ||
		!strings.Contains(s.Text, fmt.Sprintf("Bytes received by this tool: %d; saved file bytes: %d.\n", len(raw), len(s.Saved))) ||
		!strings.Contains(s.Text, "the source's total output size may be larger. Saved bytes include any JSON formatting.\n") {
		t.Fatalf("text %s", s.Text[strings.Index(s.Text, "<persisted-output>"):])
	}
	start := strings.Index(s.Saved, linksPrefix) + len(linksPrefix)
	var decoded []SearchHit
	if err := json.Unmarshal([]byte(s.Saved[start:]), &decoded); err != nil {
		t.Fatal(err)
	}
	if string(marshalHits(decoded)) != string(marshalHits(hits)) {
		t.Fatal("indenting changed the search data")
	}
	line := 0
	for i, v := range strings.Split(s.Saved, "\n") {
		if strings.Contains(v, "SEARCH_TAIL_81fa") {
			line = i + 1
		}
	}
	if line < 10 {
		t.Fatalf("the last snippet is on line %d", line)
	}
	if strings.Contains(s.Text, "\n  {") {
		t.Fatal("the preview is indented")
	}
	for _, v := range []string{"Links: invalid JSON", "plain text"} {
		if searchSaved(v) != v {
			t.Fatalf("%q changed", v)
		}
	}
	if g := ShapeText("Grep", raw, "attachment:/n2/0"); g.Saved != raw {
		t.Fatal("another tool's result was reformatted")
	}
}
