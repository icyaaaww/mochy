package sse

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/runevent"
)

// A client reads an inbox entry's quotes as attachment:/ references lined
// up with its files, "" beside an upload, and never the stored objects. A
// file whose key does not sign keeps its place as its stored form, the
// image without a URL, so neither the images nor their references move;
// an entry quoting nothing has no references.
func TestInboxEntryQuotesLineUpWithFiles(t *testing.T) {
	t.Parallel()
	q := resourceuri.AttachmentRef{Node: "n1", Index: 2}
	sign := func(key string) (string, error) {
		if strings.Contains(key, "unsigned") {
			return "", errors.New("no signature")
		}
		return "/api/blob/" + key, nil
	}
	for _, c := range []struct {
		name  string
		enc   encoder
		in    runevent.InboxEntry
		files []string
		refs  []string
	}{
		{"signed", encoder{sign: sign},
			runevent.InboxEntry{Files: []string{"image/png;u/a", "data:image/png;base64,abc", "image/png;u/b"},
				Quoted: []*resourceuri.AttachmentRef{nil, nil, &q}},
			[]string{"/api/blob/u/a", "data:image/png;base64,abc", "/api/blob/u/b"}, []string{"", "", "attachment:/n1/2"}},
		{"unsigned file keeps its place", encoder{sign: sign},
			runevent.InboxEntry{Files: []string{"image/png;u/unsigned", "image/png;u/b"}, Quoted: []*resourceuri.AttachmentRef{&q, nil}},
			[]string{"image/png;u/unsigned", "/api/blob/u/b"}, []string{"attachment:/n1/2", ""}},
		{"quoted list shorter than files", encoder{sign: sign},
			runevent.InboxEntry{Files: []string{"image/png;u/a", "image/png;u/b"}, Quoted: []*resourceuri.AttachmentRef{&q}},
			[]string{"/api/blob/u/a", "/api/blob/u/b"}, []string{"attachment:/n1/2", ""}},
		{"no quotes", encoder{sign: sign},
			runevent.InboxEntry{Files: []string{"image/png;u/a"}}, []string{"/api/blob/u/a"}, nil},
		{"silent replay signs nothing but still writes references", encoder{sign: sign, silent: true},
			runevent.InboxEntry{Files: []string{"image/png;u/a"}, Quoted: []*resourceuri.AttachmentRef{&q}},
			[]string{"image/png;u/a"}, []string{"attachment:/n1/2"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := c.enc.signInboxEntry(c.in)
			if !slices.Equal(got.Files, c.files) || !slices.Equal(got.QuotedRefs, c.refs) {
				t.Fatalf("files %v refs %q, want %v %q", got.Files, got.QuotedRefs, c.files, c.refs)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), `"quoted":`) || (c.refs == nil) == strings.Contains(string(b), `"quoted_refs"`) {
				t.Fatalf("client entry %s: want quoted_refs only when quoting and never the stored quotes", b)
			}
		})
	}
}
