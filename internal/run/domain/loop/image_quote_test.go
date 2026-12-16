package loop

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
)

// partsOf lists a projected entry's parts as "text: …" and "image: <key>".
func partsOf(nodes []wire.Node, e ProjectedEntry) []string {
	var out []string
	for _, p := range projectedNode(nodes, e).Parts {
		switch v := p.(type) {
		case wire.Text:
			out = append(out, "text: "+v.Text)
		case wire.Image:
			out = append(out, "image: "+v.Key)
		}
	}
	return out
}

const (
	catKey = "u/o1/cat.png"
	dogKey = "u/o1/dog.png"
)

// quoteFixture is a generated cat, then a turn that quotes it, uploads the
// same picture again and uploads a dog: the quote and the upload share a
// blob and differ only in being quoted.
func quoteFixture(t *testing.T) []wire.Node {
	t.Helper()
	disp, err := json.Marshal(map[string]any{"image_gen": map[string]any{"model": "img-model", "prompt": "a cat"}})
	if err != nil {
		t.Fatal(err)
	}
	return []wire.Node{
		{ID: "a_draw", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_draw"}, Display: disp,
			Parts: wire.Parts{wire.Image{Key: catKey, Mime: "image/png"}}},
		{ID: "u_ref", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_ref"}, Parts: wire.Parts{
			wire.Text{Text: "make it bluer"},
			wire.Image{Key: catKey, Mime: "image/png", QuotedRef: resourceuri.AttachmentRef{Node: "a_draw", Index: 0}},
			wire.Image{Key: catKey, Mime: "image/png"},
			wire.Image{Key: dogKey, Mime: "image/png"},
		}},
	}
}

func project(mode ImageProjectionMode, run kernel.RunID, nodes []wire.Node) ImageProjectionResult {
	return ProjectContextImages(ImageProjectionInput{Mode: mode, CurrentRun: run, Entries: timeline(nodes...), Body: shownOf(nodes)})
}

const (
	drawNote  = `[image attachment:/a_draw/0 | img-model | prompt: "a cat"]`
	quoteNote = "[quoted image 1: attachment:/a_draw/0 | image/png]"
	catLabel  = "[image 2: attachment:/u_ref/1 | user attachment | image/png]"
	dogLabel  = "[image 3: attachment:/u_ref/2 | user attachment | image/png]"
)

// In Agent mode a quoted image becomes a note naming the original and how
// to Read it; the same picture uploaded in the same message keeps its
// pixels, as does any other upload, each behind its label, numbered in the
// order the user sees them.
func TestAgentFoldsOnlyQuotedImages(t *testing.T) {
	t.Parallel()
	nodes := quoteFixture(t)
	res := project(ProjectAgentLazyRead, "r_ref", nodes)
	if got := partsOf(nodes, res.Entries[0]); !slices.Equal(got, []string{"text: " + drawNote}) {
		t.Fatalf("the model's own image = %q, want its note", got)
	}
	want := []string{
		"text: make it bluer",
		`text: [quoted image 1: attachment:/a_draw/0 | image/png | pixels not attached: if you need its details and this context has not shown it, Read("attachment:/a_draw/0")]`,
		"text: " + catLabel, "image: " + catKey,
		"text: " + dogLabel, "image: " + dogKey,
	}
	if got := partsOf(nodes, res.Entries[1]); !slices.Equal(got, want) {
		t.Fatalf("quoting turn = %q, want %q", got, want)
	}
}

// Vision Chat uses the causal forward watermark pool: while a_draw stays in
// the active window, it keeps its pixels untouched (zero cache break), the
// quoting turn folds the quote to its canonical ref and labels the duplicate
// upload with "same image as attachment:/a_draw/0", and subsequent turns keep
// Turn 1 and Turn 2 byte-for-byte identical. Once a_draw is evicted past the
// high watermark (60 -> 20), a later quote re-attaches its pixels at the quote
// site without altering a_draw.
func TestVisionChatSendsQuotedPixels(t *testing.T) {
	t.Parallel()
	nodes := quoteFixture(t)
	res := project(ProjectVisionChat, "r_ref", nodes)
	if res.Entries[0].Modified {
		t.Fatalf("active original must stay untouched to preserve cache: %+v", res.Entries[0])
	}
	sameCatLabel := "[image 2: attachment:/u_ref/1 | user attachment | image/png | same image as attachment:/a_draw/0]"
	wantRef := []string{
		"text: make it bluer",
		"text: " + quoteNote,
		"text: " + sameCatLabel,
		"text: " + dogLabel, "image: " + dogKey,
	}
	if got := partsOf(nodes, res.Entries[1]); !slices.Equal(got, wantRef) {
		t.Fatalf("quoting turn = %q, want %q", got, wantRef)
	}

	later := append(slices.Clone(nodes), wire.Node{ID: "u_next", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_next"},
		Parts: wire.Parts{wire.Text{Text: "thanks"}}})
	resLater := project(ProjectVisionChat, "r_next", later)
	if resLater.Entries[0].Modified {
		t.Fatalf("original changed on Turn 3: %+v", resLater.Entries[0])
	}
	if got := partsOf(later, resLater.Entries[1]); !slices.Equal(got, wantRef) {
		t.Fatalf("Turn 2 changed on Turn 3 (cache break): %q, want %q", got, wantRef)
	}

	// Push 60 distinct images after u_ref so a_draw is evicted (< cutPos), then
	// quote a_draw again: the new quote becomes the active pixel copy.
	evicted := slices.Clone(nodes)
	for i := range VisionMaxImages {
		evicted = append(evicted, wire.Node{
			ID:     kernel.NodeID("u_pad_" + string(rune('a'+i/26)) + string(rune('a'+i%26))),
			Role:   wire.RoleUser,
			Origin: wire.Origin{Run: "r_pad"},
			Parts:  wire.Parts{wire.Image{Key: "u/o1/pad_" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + ".png", Mime: "image/png"}},
		})
	}
	evicted = append(evicted, wire.Node{
		ID:     "u_requote",
		Role:   wire.RoleUser,
		Origin: wire.Origin{Run: "r_requote"},
		Parts: wire.Parts{
			wire.Text{Text: "look at the cat again"},
			wire.Image{Key: catKey, Mime: "image/png", QuotedRef: resourceuri.AttachmentRef{Node: "a_draw", Index: 0}},
		},
	})
	resEvicted := project(ProjectVisionChat, "r_requote", evicted)
	if !resEvicted.Entries[0].Modified || len(imagePartsOf(resEvicted.Entries[0].Node)) != 0 {
		t.Fatalf("a_draw should be evicted below cutPos: %+v", resEvicted.Entries[0])
	}
	lastEntry := resEvicted.Entries[len(resEvicted.Entries)-1]
	wantRequote := []string{
		"text: look at the cat again",
		"text: [quoted image attachment:/a_draw/0 | image/png]",
		"image: " + catKey,
	}
	if got := partsOf(evicted, lastEntry); !slices.Equal(got, wantRequote) {
		t.Fatalf("post-eviction quote = %q, want %q", got, wantRequote)
	}
}

// A pure-image model gets the turn as the user sent it: its text and its
// images, the quoted one included, in order, with no note.
func TestPureImageSendsQuotesAsSent(t *testing.T) {
	t.Parallel()
	nodes := quoteFixture(t)
	res := project(ProjectPureImage, "r_ref", nodes)
	if res.Err != nil || len(res.Entries) != 1 || res.Entries[0].Modified || res.Entries[0].Shown.Index != 1 {
		t.Fatalf("pure image should send only the untouched turn: %+v, %v", res.Entries, res.Err)
	}
	want := []string{"text: make it bluer", "image: " + catKey, "image: " + catKey, "image: " + dogKey}
	if got := partsOf(nodes, res.Entries[0]); !slices.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// A text-only model gets every image as its note, a quoted one named by
// the original, with no Read hint, since it cannot look.
func TestTextOnlyNamesQuotesByOriginal(t *testing.T) {
	t.Parallel()
	nodes := quoteFixture(t)
	res := project(ProjectTextOnly, "r_ref", nodes)
	want := []string{"text: make it bluer\n" + quoteNote + "\n" + catLabel + "\n" + dogLabel}
	if got := partsOf(nodes, res.Entries[1]); !slices.Equal(got, want) {
		t.Fatalf("folded turn = %q, want %q", got, want)
	}
}

// One image is not numbered; files do not count among the images, though
// they do among the attachments a reference numbers.
func TestImageOrdinalsCountImagesOnly(t *testing.T) {
	t.Parallel()
	one := wire.Node{ID: "u_one", Role: wire.RoleUser, Origin: wire.Origin{Run: "r"}, Parts: wire.Parts{
		wire.File{Key: "k/doc", Name: "a.pdf", Mime: "application/pdf"}, wire.Image{Key: "u/o1/bird.png", Mime: "image/png"}}}
	two := wire.Node{ID: "u_two", Role: wire.RoleUser, Origin: wire.Origin{Run: "r"}, Parts: wire.Parts{
		wire.Image{Key: catKey, Mime: "image/png"}, wire.File{Key: "k/doc", Name: "a.pdf", Mime: "application/pdf"},
		wire.Image{Key: dogKey, Mime: "image/png"}}}
	nodes := []wire.Node{one, two}
	res := project(ProjectAgentLazyRead, "r", nodes)
	if got := partsOf(nodes, res.Entries[0]); !slices.Equal(got, []string{
		"text: [image attachment:/u_one/1 | user attachment | image/png]", "image: u/o1/bird.png"}) {
		t.Fatalf("single image = %q", got)
	}
	if got := partsOf(nodes, res.Entries[1]); !slices.Equal(got, []string{
		"text: [image 1: attachment:/u_two/0 | user attachment | image/png]", "image: " + catKey,
		"text: [image 2: attachment:/u_two/2 | user attachment | image/png]", "image: " + dogKey}) {
		t.Fatalf("two images = %q", got)
	}
}

// The model's own reply whose images all keep their pixels goes out as it
// is, so its provider Extras do too; one that a note replaces keeps its
// Extras as stored, for the renderer to drop what was bound to its parts.
func TestModelRepliesKeptUntouched(t *testing.T) {
	t.Parallel()
	extras := wire.Extras{Origin: "ch-1/m", Values: map[string]json.RawMessage{"sig": json.RawMessage(`"s"`)}}
	nodes := []wire.Node{
		{ID: "a_img", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_old"}, Extras: extras,
			Parts: wire.Parts{wire.Text{Text: "here"}, wire.Image{Key: catKey, Mime: "image/png"}}},
		{ID: "u_now", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_cur"}, Parts: wire.Parts{wire.Text{Text: "nice"}}},
	}
	if res := project(ProjectVisionChat, "r_cur", nodes); res.Entries[0].Modified {
		t.Fatalf("kept reply was rewritten: %+v", res.Entries[0])
	}
	for _, mode := range []ImageProjectionMode{ProjectAgentLazyRead, ProjectTextOnly} {
		e := project(mode, "r_cur", nodes).Entries[0]
		if !e.Modified || !reflect.DeepEqual(e.Node.Extras, extras) || len(imagePartsOf(e.Node)) != 0 {
			t.Fatalf("mode %d: folded reply = %+v, want its note with its Extras as stored", mode, e)
		}
	}
}
