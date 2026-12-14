package resourceuri

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// A reference is found wherever prose or Markdown puts it, once each, in
// order; text that only looks like one is not.
func TestFindAttachments(t *testing.T) {
	a := AttachmentRef{Node: "n_1", Index: 0}
	b := AttachmentRef{Node: "n-2", Index: 12}
	cases := []struct {
		name, text string
		want       []AttachmentRef
	}{
		{"none", "no references here", nil},
		{"empty", "", nil},
		{"markdown image", "see ![cat](attachment:/n_1/0) and ![dog](attachment:/n-2/12 \"t\")", []AttachmentRef{a, b}},
		{"prose and punctuation", "first attachment:/n-2/12, then (attachment:/n_1/0).", []AttachmentRef{b, a}},
		{"quotes and brackets", "<attachment:/n_1/0> 'attachment:/n-2/12'", []AttachmentRef{a, b}},
		{"each once", "attachment:/n_1/0 attachment:/n_1/0 ATTACHMENT:/n_1/0", []AttachmentRef{a}},
		{"scheme in any case", "Attachment:/n-2/12", []AttachmentRef{b}},
		{"at text start and end", "attachment:/n_1/0", []AttachmentRef{a}},
		{"longer scheme name", "xattachment:/n_1/0 my.attachment:/n_1/0", nil},
		{"runs on into a path", "attachment:/n_1/0/x attachment:/n_1/", nil},
		{"leading zero index", "attachment:/n_1/01", nil},
		{"authority form", "attachment://n_1/0", nil},
		{"pending node", "attachment:/pending:node/0", nil},
		{"bad id byte stops the run", "attachment:/n_1/0.png", []AttachmentRef{a}},
		{"index over int32", "attachment:/n_1/2147483648", nil},
		{"other schemes", "space:/a.png https://x/attachment:/n_1/0", nil},
	}
	for _, c := range cases {
		if got := FindAttachments(c.text); !slices.Equal(got, c.want) {
			t.Errorf("%s: FindAttachments(%q) = %v, want %v", c.name, c.text, got, c.want)
		}
	}
}

func TestRekeyAttachments(t *testing.T) {
	ids := map[AttachmentRef]kernel.NodeID{
		{Node: "n", Index: 1}:    "next",
		{Node: "next", Index: 1}: "last",
	}
	const input = "![图](Attachment:/n/1) attachment:/n/10 attachment:/next/1 attachment:/n/1"
	const want = "![图](Attachment:/next/1) attachment:/n/10 attachment:/last/1 attachment:/next/1"
	if got := RekeyAttachments(input, ids, ""); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
