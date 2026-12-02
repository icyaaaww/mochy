package wire

import (
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
)

// Images and files share one numbering, so the image of a node [File, Image]
// is attachment 1; text, reasoning, calls and results are not attachments.
func TestAttachmentNumbering(t *testing.T) {
	parts := Parts{
		Reasoning{Text: "think", Signature: "s1"},
		Text{Text: "hello"},
		ToolResult{CallID: "c1", Name: "Read", Status: ToolOK, Content: "ok"},
		File{Key: "f0", Name: "doc.pdf", Mime: "application/pdf"},
		Image{Key: "k1", Mime: "image/png"},
		ToolCall{CallID: "c2", Name: "x", Args: "{}"},
		Image{Key: "k2", Mime: "image/webp", SourceRef: resourceuri.AttachmentRef{Node: "orig", Index: 0}},
	}
	if got, want := AttachmentIndices(parts), []int{-1, -1, -1, 0, 1, -1, 2}; !slices.Equal(got, want) {
		t.Fatalf("AttachmentIndices = %v, want %v", got, want)
	}
	if img, ok := ImagePartAt(parts, 1); !ok || img.Key != "k1" {
		t.Fatalf("ImagePartAt(1) = %+v, %v", img, ok)
	}
	if img, ok := ImagePartAt(parts, 2); !ok || img.Key != "k2" || img.SourceRef.Node != "orig" {
		t.Fatalf("ImagePartAt(2) = %+v, %v", img, ok)
	}
	for _, idx := range []int{-1, 0, 3} { // 0 is the file, 3 is past the end
		if img, ok := ImagePartAt(parts, idx); ok {
			t.Errorf("ImagePartAt(%d) = %+v, want none", idx, img)
		}
	}
	if got := AttachmentIndices(nil); len(got) != 0 {
		t.Fatalf("AttachmentIndices(nil) = %v", got)
	}
}

// A tool writes pending references before its result node has an ID; the
// loop binds them to the minted ID and to nothing else.
func TestPendingAttachmentRefs(t *testing.T) {
	text := "Images:\n- " + PendingAttachmentRef(0) + "\n- " + PendingAttachmentRef(1)
	if _, err := resourceuri.Parse(PendingAttachmentRef(0)); err == nil {
		t.Fatal("a pending reference parses as a real one")
	}
	want := "Images:\n- attachment:/n_99/0\n- attachment:/n_99/1"
	if got := ResolvePendingAttachmentRefs(text, "n_99"); got != want {
		t.Fatalf("ResolvePendingAttachmentRefs = %q, want %q", got, want)
	}
	if got := ResolvePendingAttachmentRefs(text, ""); got != text {
		t.Fatalf("no node changed the text: %q", got)
	}
	plain := "see attachment:/n_1/0"
	if got := ResolvePendingAttachmentRefs(plain, "n_99"); got != plain {
		t.Fatalf("a real reference changed: %q", got)
	}
}

// History stores an image's references as {node, idx} objects under
// source and quoted, never as attachment:/ strings, and omits them when
// unset so an older server reads the part as before.
func TestImageRefsStoredStructured(t *testing.T) {
	n := Node{ID: "t1", Role: RoleTool, Parts: Parts{
		ToolResult{CallID: "c1", Name: "Read", Status: ToolOK, Content: "viewed"},
		Image{Key: "k/scaled", Mime: "image/jpeg", SourceRef: resourceuri.AttachmentRef{Node: "a1", Index: 2}},
	}}
	raw, err := Encode(n)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw.Body)
	if !strings.Contains(body, `"source":{"node":"a1","idx":2}`) || strings.Contains(body, "attachment:/") {
		t.Fatalf("encoded body = %s", body)
	}
	e, err := Upcast(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.(Node).Parts[1].(Image); got.SourceRef != (resourceuri.AttachmentRef{Node: "a1", Index: 2}) || !got.QuotedRef.IsZero() {
		t.Fatalf("round trip = %+v", got)
	}

	q := Node{ID: "u1", Role: RoleUser, Parts: Parts{
		Image{Key: "k/a", Mime: "image/png", QuotedRef: resourceuri.AttachmentRef{Node: "a0", Index: 0}},
		Image{Key: "k/b", Mime: "image/png"},
	}}
	raw, err = Encode(q)
	if err != nil {
		t.Fatal(err)
	}
	body = string(raw.Body)
	if strings.Count(body, `"quoted":{"node":"a0","idx":0}`) != 1 || strings.Contains(body, `"source"`) {
		t.Fatalf("encoded body = %s", body)
	}
	e, err = Upcast(raw)
	if err != nil {
		t.Fatal(err)
	}
	ps := e.(Node).Parts
	if ps[0].(Image).QuotedRef.Node != "a0" || !ps[1].(Image).QuotedRef.IsZero() {
		t.Fatalf("round trip = %+v", ps)
	}
}

func TestImageOriginKey(t *testing.T) {
	orig := Node{ID: "a1", Role: RoleAssistant, Parts: Parts{Text{Text: "x"}, File{Key: "f"}, Image{Key: "k/orig", Mime: "image/png"}}}
	lookup := OriginLookup([]PathEntry{{Entry: orig}})
	src := resourceuri.AttachmentRef{Node: "a1", Index: 1}
	for _, c := range []struct {
		name   string
		node   kernel.NodeID
		idx    int
		img    Image
		lookup func(resourceuri.AttachmentRef) (string, bool)
		want   string
	}{
		{"an original is its key", "a1", 1, Image{Key: "k/orig"}, lookup, "key:k/orig"},
		{"a copy is its original's key", "t1", 0, Image{Key: "k/scaled", SourceRef: src}, lookup, "key:k/orig"},
		{"a quoted image is the quoted key", "u2", 0, Image{Key: "k/orig", QuotedRef: src}, lookup, "key:k/orig"},
		{"a copy of an original not found is the original's ref", "t1", 0,
			Image{Key: "k/scaled", SourceRef: resourceuri.AttachmentRef{Node: "gone", Index: 0}}, lookup, "ref:attachment:/gone/0"},
		{"a copy without a lookup is the original's ref", "t1", 0, Image{Key: "k/scaled", SourceRef: src}, nil, "ref:attachment:/a1/1"},
		{"a source naming the file is not found", "t1", 0,
			Image{Key: "k/scaled", SourceRef: resourceuri.AttachmentRef{Node: "a1", Index: 0}}, lookup, "ref:attachment:/a1/0"},
		{"an inline-only image is its place, no ref", "u1", 3, Image{Data: "aGk="}, lookup, "inline:u1/3"},
	} {
		if got := ImageOriginKey(c.node, c.idx, c.img, c.lookup); got != c.want {
			t.Errorf("%s: ImageOriginKey = %q, want %q", c.name, got, c.want)
		}
	}
	if _, ok := lookup(resourceuri.AttachmentRef{Node: "a1", Index: 5}); ok {
		t.Fatal("lookup found an index past the end")
	}
	inline := OriginLookup([]PathEntry{{Entry: Node{ID: "u1", Parts: Parts{Image{Data: "aGk="}}}}})
	if _, ok := inline(resourceuri.AttachmentRef{Node: "u1", Index: 0}); ok {
		t.Fatal("lookup found an inline-only image")
	}
}
