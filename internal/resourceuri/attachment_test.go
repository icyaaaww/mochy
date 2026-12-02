package resourceuri

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// Every case the fixture parses as an attachment is Valid and formats back
// to the same reference written lower case.
func TestAttachmentRoundTrip(t *testing.T) {
	n := 0
	for _, c := range loadFixture(t).Parse {
		if c.Kind != "attachment" {
			continue
		}
		n++
		p, err := Parse(c.In)
		if err != nil {
			t.Fatal(err)
		}
		if !p.Attachment.Valid() {
			t.Errorf("Parse(%q).Attachment = %+v, not Valid", c.In, p.Attachment)
		}
		out := p.Attachment.Format()
		if out != strings.ToLower(c.In[:len(SchemeAttachment)])+c.In[len(SchemeAttachment):] {
			t.Errorf("Format of %q = %q", c.In, out)
		}
		if back, err := Parse(out); err != nil || back != p {
			t.Errorf("round trip of %q = %+v, %v; want %+v", c.In, back, err, p)
		}
		if got := FormatAttachment(p.Attachment.Node, p.Attachment.Index); got != out {
			t.Errorf("FormatAttachment(%q, %d) = %q, want %q", p.Attachment.Node, p.Attachment.Index, got, out)
		}
	}
	if n == 0 {
		t.Fatal("fixture has no attachment case")
	}
}

func TestAttachmentRefValidAndFormat(t *testing.T) {
	long := AttachmentRef{Node: kernel.NodeID("n" + strings.Repeat("x", 128)), Index: 0}
	for _, c := range []struct {
		a     AttachmentRef
		valid bool
		out   string
	}{
		{AttachmentRef{Node: "n_1", Index: 0}, true, "attachment:/n_1/0"},
		{AttachmentRef{Node: "N-1", Index: math.MaxInt32}, true, "attachment:/N-1/2147483647"},
		{AttachmentRef{}, false, ""},
		{AttachmentRef{Node: "n1", Index: -1}, false, ""},
		{AttachmentRef{Node: "n1", Index: math.MaxInt32 + 1}, false, "attachment:/n1/2147483648"},
		{AttachmentRef{Node: "bad.id", Index: 0}, false, "attachment:/bad.id/0"},
		{long, false, long.Format()},
	} {
		if got := c.a.Valid(); got != c.valid {
			t.Errorf("%+v.Valid() = %v, want %v", c.a, got, c.valid)
		}
		if got := c.a.Format(); got != c.out {
			t.Errorf("%+v.Format() = %q, want %q", c.a, got, c.out)
		}
		if _, err := Parse(c.a.Format()); c.valid && err != nil {
			t.Errorf("Parse(%+v.Format()) = %v", c.a, err)
		} else if !c.valid && c.out != "" && err == nil {
			t.Errorf("Parse(%q) of an invalid ref succeeded", c.out)
		}
	}
}

// History stores a reference as {"node", "idx"}, and the zero value not at
// all where a field is omitzero.
func TestAttachmentRefJSON(t *testing.T) {
	b, err := json.Marshal(struct {
		A AttachmentRef `json:"a,omitzero"`
		Z AttachmentRef `json:"z,omitzero"`
	}{A: AttachmentRef{Node: "n1", Index: 2}})
	if err != nil || string(b) != `{"a":{"node":"n1","idx":2}}` {
		t.Fatalf("Marshal = %s, %v", b, err)
	}
	if !(AttachmentRef{}).IsZero() || (AttachmentRef{Node: "n1"}).IsZero() {
		t.Fatal("IsZero is wrong")
	}
}

// Binary attachments are numbered in order whatever their kind, and only
// they: a node [text, file, image] numbers its image 1.
func TestAttachmentIndices(t *testing.T) {
	kinds := map[string]PartKind{"text": PartNonBinary, "call": PartNonBinary, "image": PartImage, "file": PartFile}
	kind := func(s string) PartKind { return kinds[s] }
	for _, c := range []struct {
		parts []string
		want  []int
	}{
		{nil, []int{}},
		{[]string{"text"}, []int{-1}},
		{[]string{"text", "file", "image"}, []int{-1, 0, 1}},
		{[]string{"image", "text", "image", "call", "file", "image"}, []int{0, -1, 1, -1, 2, 3}},
	} {
		got := AttachmentIndices(c.parts, kind)
		if !slices.Equal(got, c.want) {
			t.Errorf("AttachmentIndices(%v) = %v, want %v", c.parts, got, c.want)
		}
		for pos, idx := range got {
			if idx < 0 {
				continue
			}
			if at, ok := PartIndexAt(c.parts, kind, idx); !ok || at != pos {
				t.Errorf("PartIndexAt(%v, %d) = %d, %v; want %d", c.parts, idx, at, ok, pos)
			}
		}
		n := 0
		for _, idx := range got {
			if idx >= 0 {
				n++
			}
		}
		for _, idx := range []int{-1, n, n + 5} {
			if at, ok := PartIndexAt(c.parts, kind, idx); ok {
				t.Errorf("PartIndexAt(%v, %d) = %d, want none", c.parts, idx, at)
			}
		}
	}
}

// Every occurrence of one picture gets one key: a copy that names an
// original whose key was found merges with it; one whose original was not
// found is named by that original's reference; an inline-only image, which
// has no reference, by its place.
func TestOriginKey(t *testing.T) {
	self := AttachmentRef{Node: "t1", Index: 2}
	src := AttachmentRef{Node: "a1", Index: 1}
	for _, c := range []struct {
		key       string
		source    AttachmentRef
		sourceKey string
		want      string
	}{
		{"k/copy", src, "k/orig", "key:k/orig"},
		{"k/copy", src, "", "ref:attachment:/a1/1"},
		{"k/own", AttachmentRef{}, "", "key:k/own"},
		{"k/own", AttachmentRef{}, "ignored", "key:k/own"},
		{"", AttachmentRef{}, "", "inline:t1/2"},
	} {
		if got := OriginKey(self, c.key, c.source, c.sourceKey); got != c.want {
			t.Errorf("OriginKey(%q, %+v, %q) = %q, want %q", c.key, c.source, c.sourceKey, got, c.want)
		}
	}
}
