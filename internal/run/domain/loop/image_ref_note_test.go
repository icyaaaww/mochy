package loop

import (
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// A folded image is named by its place among its node's attachments, a
// file before it counting too; an image kept only inline has no reference
// and is named as such, never by a made-up one, folded, kept or oversized.
func TestImageNotesNameAttachments(t *testing.T) {
	t.Parallel()
	nodes := []wire.Node{
		{ID: "a1", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_old", Model: "m"}, Parts: wire.Parts{
			wire.Text{Text: "here"},
			wire.File{Key: "k/doc", Name: "a.pdf", Mime: "application/pdf"},
			wire.Image{Key: "k/one", Mime: "image/png"},
			wire.Image{Mime: "image/gif", Data: "R0lGOD=="},
		}},
		{ID: "u2", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_cur"}, Parts: wire.Parts{
			wire.Text{Text: "and?"},
			wire.Image{Key: "k/two", Mime: "image/png"},
			wire.Image{Mime: "image/gif", Data: "R0lGOD=="},
		}},
	}
	res := ProjectContextImages(ImageProjectionInput{Mode: ProjectTextOnly, CurrentRun: "r_cur", Entries: timeline(nodes...), Body: shownOf(nodes)})
	want := "here[image attachment:/a1/1 | m | image/png][image (inline, unaddressable) | m | image/gif]"
	if got := textOf(res.Entries[0].Node); !res.Entries[0].Modified || got != want {
		t.Fatalf("folded text = %q, want %q", got, want)
	}
	want = "and?\n[image 1: attachment:/u2/0 | user attachment | image/png]\n[image 2: (inline, unaddressable) | user attachment | image/gif]"
	if got := textOf(res.Entries[1].Node); got != want {
		t.Fatalf("folded user text = %q, want %q", got, want)
	}

	kept := ProjectContextImages(ImageProjectionInput{Mode: ProjectAgentLazyRead, CurrentRun: "r_cur", Entries: timeline(nodes...), Body: shownOf(nodes)})
	if got := partsOf(nodes, kept.Entries[1]); !slices.Equal(got, []string{"text: and?",
		"text: [image 1: attachment:/u2/0 | user attachment | image/png]", "image: k/two",
		"text: [image 2: (inline, unaddressable) | user attachment | image/gif]", "image: "}) {
		t.Fatalf("kept user images = %q", got)
	}

	big := imageNote{node: nodes[0], attach: 2, img: wire.Image{Mime: "image/png", Data: "R0lGOD=="}}
	if got := big.oversized(true); !strings.HasPrefix(got, "[image (inline, unaddressable) |") || strings.Contains(got, "cloud_pull") {
		t.Fatalf("oversized inline note = %q", got)
	}
	if got := (imageNote{node: wire.Node{Role: wire.RoleUser}, img: wire.Image{Key: "k"}}).text(false); got != "[image (inline, unaddressable) | user attachment]" {
		t.Fatalf("note of a node without an id = %q", got)
	}
}
