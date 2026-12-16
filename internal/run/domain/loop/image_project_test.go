package loop

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

func shownOf(nodes []wire.Node) []Shown {
	out := make([]Shown, len(nodes))
	for i := range nodes {
		out[i] = Shown{Kind: ShowNode, Index: i}
	}
	return out
}

func imagePartsOf(n wire.Node) []wire.Image {
	var out []wire.Image
	for _, p := range n.Parts {
		if img, ok := p.(wire.Image); ok {
			out = append(out, img)
		}
	}
	return out
}

func textOf(n wire.Node) string {
	var b strings.Builder
	for _, p := range n.Parts {
		if t, ok := p.(wire.Text); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func TestProjectPureImageDropsHistory(t *testing.T) {
	t.Parallel()
	nodes := []wire.Node{
		{ID: "u1", Role: wire.RoleUser, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{wire.Text{Text: "old prompt"}}},
		{ID: "a1", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{wire.Image{Key: "u/o1/old.png", Mime: "image/png"}}},
		{ID: "u2", Role: wire.RoleUser, Origin: wire.Origin{Run: "r2"}, Parts: wire.Parts{
			wire.Text{Text: "paint a lighthouse"},
			wire.Image{Key: "u/o1/ref.png", Mime: "image/png"},
		}},
		{ID: "u3", Role: wire.RoleUser, Origin: wire.Origin{Run: "r2"}, Display: json.RawMessage(`{"system_reminder":true}`),
			Parts: wire.Parts{wire.Text{Text: "system notice"}}},
	}
	res := ProjectContextImages(ImageProjectionInput{
		Mode:       ProjectPureImage,
		CurrentRun: "r2",
		Entries:    timeline(nodes...),
		Body:       shownOf(nodes),
	})
	if res.Err != nil || len(res.Entries) != 1 || res.Entries[0].Shown.Index != 2 || res.Entries[0].Modified {
		t.Fatalf("pure image entries = %+v, err=%v, want only unmodified current-run user index 2", res.Entries, res.Err)
	}

	// Without a user node belonging to CurrentRun (e.g., TaskNotice-only wake),
	// projectPureImage refuses to redraw an earlier turn's prompt.
	missing := ProjectContextImages(ImageProjectionInput{
		Mode:       ProjectPureImage,
		CurrentRun: "r3",
		Entries:    timeline(nodes...),
		Body:       shownOf(nodes),
	})
	if !errors.Is(missing.Err, ErrMissingPureImageTurn) {
		t.Fatalf("missing current-run user turn err = %v, want ErrMissingPureImageTurn", missing.Err)
	}

	// Regenerate/continue explicitly opts into historical anchor resolution.
	regen := ProjectContextImages(ImageProjectionInput{
		Mode:                  ProjectPureImage,
		CurrentRun:            "r3",
		AllowHistoricalAnchor: true,
		Entries:               timeline(nodes...),
		Body:                  shownOf(nodes),
	})
	if regen.Err != nil || len(regen.Entries) != 1 || regen.Entries[0].Shown.Index != 2 {
		t.Fatalf("regenerate anchor entries = %+v, err=%v", regen.Entries, regen.Err)
	}
}

func TestProjectTextOnlyFoldsAllImages(t *testing.T) {
	t.Parallel()
	disp, err := json.Marshal(map[string]any{
		"image_gen": map[string]any{
			"model":  "img-gen-model",
			"prompt": "red fox in snow",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodes := []wire.Node{
		{ID: "u1", Role: wire.RoleUser, Parts: wire.Parts{
			wire.Text{Text: "describe this"},
			wire.Image{Key: "u/o1/u.png", Mime: "image/png"},
		}},
		{ID: "a1", Role: wire.RoleAssistant, Display: disp, Parts: wire.Parts{
			wire.Image{Key: "u/o1/g.png", Mime: "image/png"},
		}},
		{ID: "t_gen", Role: wire.RoleTool, Parts: wire.Parts{
			wire.ToolResult{CallID: "c1", Name: toolsdomain.ToolGenerateImage, Content: "Generated attachment:/t_gen/0", Status: wire.ToolOK},
			wire.Image{Key: "u/o1/tool_gen.png", Mime: "image/png"},
		}},
		{ID: "t_insp", Role: wire.RoleTool, Parts: wire.Parts{
			wire.ToolResult{CallID: "c2", Name: toolsdomain.ToolRead, Content: "Inspected image", Status: wire.ToolOK},
			wire.Image{Key: "u/o1/insp.png", Mime: "image/png", SourceRef: resourceuri.AttachmentRef{Node: "a1", Index: 0}},
		}},
	}
	res := ProjectContextImages(ImageProjectionInput{
		Mode:    ProjectTextOnly,
		Entries: timeline(nodes...),
		Body:    shownOf(nodes),
	})
	for i, e := range res.Entries {
		if !e.Modified {
			t.Fatalf("entry %d should be modified", i)
		}
		if imgs := imagePartsOf(e.Node); len(imgs) != 0 {
			t.Fatalf("entry %d still carries %d image(s)", i, len(imgs))
		}
	}
	if got := textOf(res.Entries[0].Node); !strings.Contains(got, "attachment:/u1/0") || !strings.Contains(got, "describe this") {
		t.Fatalf("user node projected text = %q", got)
	}
	if got := textOf(res.Entries[1].Node); !strings.Contains(got, "attachment:/a1/0") || !strings.Contains(got, "img-gen-model") || !strings.Contains(got, "red fox in snow") {
		t.Fatalf("assistant node projected text = %q", got)
	}
	if r, ok := res.Entries[2].Node.Result(); !ok || r.Content != "Generated attachment:/t_gen/0" {
		t.Fatalf("display-only generate_image tool result = %+v", r)
	}
	if r, ok := res.Entries[3].Node.Result(); !ok || !strings.Contains(r.Content, "attachment:/t_insp/0") || !strings.Contains(r.Content, "copy of attachment:/a1/0") {
		t.Fatalf("Read copy tool result = %+v", r)
	}
}

func TestProjectAgentLazyRead(t *testing.T) {
	t.Parallel()
	pureDisp, err := json.Marshal(map[string]any{
		"image_gen": map[string]any{"model": "pure-img", "prompt": "castle", "pure_image": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodes := []wire.Node{
		// Historical user attachment on a pure-image run, marked so at its
		// admission: folded to ref.
		{ID: "u_pure", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_pure"}, Display: json.RawMessage(`{"pure_image":true}`), Parts: wire.Parts{
			wire.Text{Text: "edit this"},
			wire.Image{Key: "u/o1/ref.png", Mime: "image/png"},
		}},
		// Historical pure-image assistant reply: folded to ref.
		{ID: "a_pure", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_pure"}, Display: pureDisp, Parts: wire.Parts{
			wire.Image{Key: "u/o1/out.png", Mime: "image/png"},
		}},
		// Historical conversational/Agent user attachment: pixels kept.
		{ID: "u_chat", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_chat"}, Parts: wire.Parts{
			wire.Text{Text: "normal upload"},
			wire.Image{Key: "u/o1/upload.png", Mime: "image/png"},
		}},
		// generate_image tool node: display-only pixels stripped.
		{ID: "t_gen", Role: wire.RoleTool, Origin: wire.Origin{Run: "r_agent"}, Parts: wire.Parts{
			wire.ToolResult{CallID: "c1", Name: toolsdomain.ToolGenerateImage, Content: "Saved attachment:/t_gen/0", Status: wire.ToolOK},
			wire.Image{Key: "u/o1/gen.png", Mime: "image/png"},
		}},
		// Read copy: pixels kept.
		{ID: "t_insp", Role: wire.RoleTool, Origin: wire.Origin{Run: "r_agent"}, Parts: wire.Parts{
			wire.ToolResult{CallID: "c2", Name: toolsdomain.ToolRead, Content: "Loaded", Status: wire.ToolOK},
			wire.Image{Key: "u/o1/insp.png", Mime: "image/png", SourceRef: resourceuri.AttachmentRef{Node: "t_gen", Index: 0}},
		}},
		// Current-turn user attachment: pixels kept.
		{ID: "u_cur", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_agent"}, Parts: wire.Parts{
			wire.Text{Text: "compare"},
			wire.Image{Key: "u/o1/cur.png", Mime: "image/png"},
		}},
	}
	res := ProjectContextImages(ImageProjectionInput{
		Mode:       ProjectAgentLazyRead,
		CurrentRun: "r_agent",
		Entries:    timeline(nodes...),
		Body:       shownOf(nodes),
	})
	if !res.Entries[0].Modified || len(imagePartsOf(res.Entries[0].Node)) != 0 || !strings.Contains(textOf(res.Entries[0].Node), "attachment:/u_pure/0") {
		t.Fatalf("pure-image user ref should fold: %+v", res.Entries[0])
	}
	if !res.Entries[1].Modified || len(imagePartsOf(res.Entries[1].Node)) != 0 || !strings.Contains(textOf(res.Entries[1].Node), "attachment:/a_pure/0") {
		t.Fatalf("assistant image should fold: %+v", res.Entries[1])
	}
	if got := partsOf(nodes, res.Entries[2]); !slices.Equal(got, []string{"text: normal upload",
		"text: [image attachment:/u_chat/0 | user attachment | image/png]", "image: u/o1/upload.png"}) {
		t.Fatalf("conversational user attachment should keep its pixels behind its label: %q", got)
	}
	if !res.Entries[3].Modified || len(imagePartsOf(res.Entries[3].Node)) != 0 {
		t.Fatalf("generate_image tool pixels must be stripped: %+v", res.Entries[3])
	}
	if r, ok := res.Entries[4].Node.Result(); len(imagePartsOf(res.Entries[4].Node)) != 1 || !ok ||
		r.Content != "Loaded\n[image attachment:/t_insp/0 | copy of attachment:/t_gen/0]" {
		t.Fatalf("Read copy should keep its pixels, labelled in its text: %+v", res.Entries[4].Node)
	}
	if len(imagePartsOf(projectedNode(nodes, res.Entries[5]))) != 1 {
		t.Fatalf("current-turn user attachment must keep its pixels: %+v", res.Entries[5])
	}
}

func TestProjectAgentLazyReadDetectsFailedCustomPureImageTurn(t *testing.T) {
	t.Parallel()
	// Custom pure-image model whose turn failed before committing an assistant
	// reply still carries Display {"pure_image":true} on its user node.
	nodes := []wire.Node{
		{
			ID:      "u_failed_pure",
			Role:    wire.RoleUser,
			Origin:  wire.Origin{Run: "r_custom_pure", Model: "custom-img-model"},
			Display: json.RawMessage(`{"pure_image":true}`),
			Parts: wire.Parts{
				wire.Text{Text: "edit this"},
				wire.Image{Key: "u/o1/ref.png", Mime: "image/png"},
			},
		},
		{
			ID:     "u_agent",
			Role:   wire.RoleUser,
			Origin: wire.Origin{Run: "r_agent"},
			Parts:  wire.Parts{wire.Text{Text: "try again with agent"}},
		},
	}
	res := ProjectContextImages(ImageProjectionInput{
		Mode:       ProjectAgentLazyRead,
		CurrentRun: "r_agent",
		Entries:    timeline(nodes...),
		Body:       shownOf(nodes),
	})
	if !res.Entries[0].Modified || len(imagePartsOf(res.Entries[0].Node)) != 0 ||
		!strings.Contains(textOf(res.Entries[0].Node), "attachment:/u_failed_pure/0") {
		t.Fatalf("failed custom pure-image user ref should fold: %+v", res.Entries[0])
	}
}

// sentImageCount counts the image parts the projected request carries.
// projectedNode is the node an entry sends: its rewrite, or else the original.
func projectedNode(nodes []wire.Node, e ProjectedEntry) wire.Node {
	if e.Modified {
		return e.Node
	}
	return nodes[e.Shown.Index]
}

func sentImageCount(nodes []wire.Node, res ImageProjectionResult) int {
	n := 0
	for _, e := range res.Entries {
		n += len(imagePartsOf(projectedNode(nodes, e)))
	}
	return n
}

// inspectCopy is a historical Read result whose resized copy names the
// image it was derived from.
func inspectCopy(id kernel.NodeID, key string, sourceRef resourceuri.AttachmentRef) wire.Node {
	return wire.Node{ID: id, Role: wire.RoleTool, Origin: wire.Origin{Run: "r_agent"}, Parts: wire.Parts{
		wire.ToolResult{CallID: "call_" + string(id), Name: toolsdomain.ToolRead, Content: "inspected", Status: wire.ToolOK},
		wire.Image{Key: key, Mime: "image/jpeg", SourceRef: sourceRef},
	}}
}

func projectVision(nodes []wire.Node) ImageProjectionResult {
	return ProjectContextImages(ImageProjectionInput{
		Mode:       ProjectVisionChat,
		CurrentRun: "r_cur",
		Entries:    timeline(nodes...),
		Body:       shownOf(nodes),
	})
}

func TestProjectVisionChatDedupsByOriginalBlob(t *testing.T) {
	t.Parallel()
	gen := wire.Node{ID: "a_gen", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_old"}, Parts: wire.Parts{
		wire.Image{Key: "u/o1/gen.png", Mime: "image/png"},
	}}
	insp := inspectCopy("t_insp", "u/o1/resized.jpg", resourceuri.AttachmentRef{Node: "a_gen", Index: 0})
	reattach := wire.Node{ID: "u_cur", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_cur"}, Parts: wire.Parts{
		wire.Text{Text: "make the sky darker"},
		wire.Image{Key: "u/o1/gen.png", Mime: "image/png"},
	}}
	ask := wire.Node{ID: "u_ask", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_cur"}, Parts: wire.Parts{
		wire.Text{Text: "what color is the hat?"},
	}}

	t.Run("inspection copy folds causally behind active original", func(t *testing.T) {
		nodes := []wire.Node{gen, insp, ask}
		res := projectVision(nodes)
		if res.Entries[0].Modified {
			t.Fatalf("original must remain untouched for cache stability: %+v", res.Entries[0])
		}
		if r, ok := res.Entries[1].Node.Result(); !ok || len(imagePartsOf(res.Entries[1].Node)) != 0 ||
			!strings.Contains(r.Content, "copy of attachment:/a_gen/0") {
			t.Fatalf("later inspection copy should fold to copy-of note: %+v", res.Entries[1])
		}
		if got := sentImageCount(nodes, res); got != 1 {
			t.Fatalf("sent %d images, want 1", got)
		}
	})

	t.Run("re-attached historical image folds causally with same-image-as note", func(t *testing.T) {
		nodes := []wire.Node{gen, reattach}
		res := projectVision(nodes)
		if res.Entries[0].Modified {
			t.Fatalf("original must remain untouched for cache stability: %+v", res.Entries[0])
		}
		if got := textOf(res.Entries[1].Node); len(imagePartsOf(res.Entries[1].Node)) != 0 ||
			!strings.Contains(got, "same image as attachment:/a_gen/0") {
			t.Fatalf("later re-attachment should fold with eternal identity note: %q", got)
		}
		if got := sentImageCount(nodes, res); got != 1 {
			t.Fatalf("sent %d images, want 1", got)
		}
	})

	t.Run("original, inspection copy and re-attachment send one copy at original", func(t *testing.T) {
		nodes := []wire.Node{gen, insp, reattach}
		res := projectVision(nodes)
		if res.Entries[0].Modified || len(imagePartsOf(res.Entries[1].Node)) != 0 || len(imagePartsOf(res.Entries[2].Node)) != 0 {
			t.Fatalf("later copies should fold causally behind original: %+v", res.Entries)
		}
		if got := sentImageCount(nodes, res); got != 1 {
			t.Fatalf("sent %d images, want 1", got)
		}
	})

	t.Run("same message repeated attachment sends first pixels and labels repeat", func(t *testing.T) {
		twice := wire.Node{ID: "u_twice", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_cur"}, Parts: wire.Parts{
			wire.Image{Key: "u/o1/gen.png", Mime: "image/png"},
			wire.Text{Text: "before and after"},
			wire.Image{Key: "u/o1/gen.png", Mime: "image/png"},
		}}
		nodes := []wire.Node{twice}
		res := projectVision(nodes)
		if got := sentImageCount(nodes, res); got != 1 {
			t.Fatalf("sent %d images, want 1", got)
		}
		if got := textOf(res.Entries[0].Node); !strings.Contains(got, "same image as attachment:/u_twice/0") {
			t.Fatalf("second identical attachment lacks same-image-as note: %q", got)
		}
	})

	// An inline-only image has no reference, so nothing can name it as an
	// original: a copy claiming it does not merge with it.
	t.Run("keyless original merges with nothing by reference", func(t *testing.T) {
		inline := wire.Node{ID: "a_inline", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_old"}, Parts: wire.Parts{
			wire.Image{Mime: "image/png", Data: "iVBORw0KGgo="},
		}}
		nodes := []wire.Node{inline, inspectCopy("t_inline", "u/o1/inline.jpg", resourceuri.AttachmentRef{Node: "a_inline", Index: 0}), ask}
		res := projectVision(nodes)
		if res.Entries[0].Modified || sentImageCount(nodes, res) != 2 {
			t.Fatalf("keyless original should stay apart from the copy: %+v", res.Entries)
		}
	})
}

func TestProjectVisionChatUnresolvableSourceRefStaysDistinct(t *testing.T) {
	t.Parallel()
	nodes := []wire.Node{
		{ID: "a1", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_old"}, Parts: wire.Parts{
			wire.Image{Key: "u/o1/a1.png", Mime: "image/png"},
		}},
		// Blob keys spelled like the dangling SourceRefs below name other images.
		{ID: "a2", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r_old"}, Parts: wire.Parts{
			wire.Image{Key: "attachment:/gone/0", Mime: "image/png"},
			wire.Image{Key: "not-a-ref", Mime: "image/png"},
			wire.Image{Key: "attachment:/a1/3", Mime: "image/png"},
		}},
		inspectCopy("t_gone", "u/o1/c1.jpg", resourceuri.AttachmentRef{Node: "gone", Index: 0}),
		inspectCopy("t_range", "u/o1/c2.jpg", resourceuri.AttachmentRef{Node: "a1", Index: 3}),
		inspectCopy("t_bad", "u/o1/c3.jpg", resourceuri.AttachmentRef{Node: "not-a-ref", Index: -1}),
		{ID: "u_ask", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_cur"}, Parts: wire.Parts{
			wire.Text{Text: "compare them"},
		}},
	}
	res := projectVision(nodes)
	for i, e := range res.Entries[:2] {
		if e.Modified {
			t.Fatalf("entry %d folded; an unresolvable SourceRef must not merge with another image", i)
		}
	}
	if got := sentImageCount(nodes, res); got != 7 {
		t.Fatalf("sent %d images, want all 7", got)
	}
}

// visionBudgetFixture builds hist single-image historical nodes of histRaw
// bytes each, oldest first, then one current-turn user node carrying cur
// images of curRaw bytes each.
func visionBudgetFixture(hist int, histRaw int64, cur int, curRaw int64) ([]wire.Node, map[string]int64) {
	var nodes []wire.Node
	sizes := make(map[string]int64)
	for i := range hist {
		key := fmt.Sprintf("u/o1/h%d.png", i)
		sizes[key] = histRaw
		nodes = append(nodes, wire.Node{
			ID:     kernel.NodeID(fmt.Sprintf("a%d", i)),
			Role:   wire.RoleAssistant,
			Origin: wire.Origin{Run: "r_old"},
			Parts:  wire.Parts{wire.Image{Key: key, Mime: "image/png"}},
		})
	}
	parts := wire.Parts{wire.Text{Text: "compare"}}
	for i := range cur {
		key := fmt.Sprintf("u/o1/c%d.png", i)
		sizes[key] = curRaw
		parts = append(parts, wire.Image{Key: key, Mime: "image/png"})
	}
	nodes = append(nodes, wire.Node{ID: "u_cur", Role: wire.RoleUser, Origin: wire.Origin{Run: "r_cur"}, Parts: parts})
	return nodes, sizes
}

func TestProjectVisionChatBudgetFoldsOnlyHistory(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		hist       int
		histRaw    int64
		cur        int
		curRaw     int64
		wantFolded int
	}{
		// 58 + 2 = 60 stays at high watermark with zero folding.
		{"at high watermark 60", 58, 100 << 10, 2, 100 << 10, 0},
		// 59 + 2 = 61 crosses VisionMaxImages (60): drops to VisionRetainImages (20), folding oldest 41.
		{"image count high to low watermark", 59, 100 << 10, 2, 100 << 10, 41},
		// 5 x 3 MiB is 20 MiB of base64 (> 16 MiB): drops to <= 16 MiB / 3 (~5.33 MiB), retaining newest 1 (4 MiB).
		{"history payload watermark", 5, 3 << 20, 0, 0, 4},
		// Three 5 MiB inline photos (fitted to 3.5 MiB each, ~14 MiB base64) + 12 x 300 KiB (~4.8 MiB)
		// crosses 16 MiB; current turn alone (~14 MiB) exceeds low watermark (5.33 MiB) so all 12 historical fold.
		{"shared payload", 12, 300 << 10, 3, 5 << 20, 12},
		// Four 5 MiB inline photos (~18.7 MiB base64 after fitting) exceed the
		// budget alone: all historical fold and the round still goes out with all four.
		{"current turn alone over payload", 10, 100 << 10, 4, 5 << 20, 10},
		// A 21.8 MiB historical image on an inline channel is estimated at
		// b64(min(raw, 3.5 MiB)) (~4.67 MiB) and stays within the 16 MiB budget.
		{"21.8 MiB history fits inline budget", 1, 22_858_956, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			nodes, sizes := visionBudgetFixture(c.hist, c.histRaw, c.cur, c.curRaw)
			res := ProjectContextImages(ImageProjectionInput{
				Mode:       ProjectVisionChat,
				CurrentRun: "r_cur",
				Entries:    timeline(nodes...),
				Body:       shownOf(nodes),
				ImageSizes: sizes,
			})
			if res.Err != nil {
				t.Fatalf("err = %v, want nil", res.Err)
			}
			for i := range c.hist {
				folded := res.Entries[i].Modified && len(imagePartsOf(res.Entries[i].Node)) == 0
				if folded != (i < c.wantFolded) {
					t.Fatalf("historical entry %d folded=%v, want the oldest %d folded", i, folded, c.wantFolded)
				}
			}
			if got := len(imagePartsOf(projectedNode(nodes, res.Entries[c.hist]))); got != c.cur {
				t.Fatalf("current turn sent %d images, want all %d", got, c.cur)
			}
		})
	}
}

func TestVisionPoolMultiOverflowCacheStability(t *testing.T) {
	t.Parallel()
	var nodes []wire.Node
	sizes := make(map[string]int64)
	addTurn := func(i int, key string) {
		sizes[key] = 50 << 10
		nodes = append(nodes, wire.Node{
			ID:     kernel.NodeID(fmt.Sprintf("u%d", i)),
			Role:   wire.RoleUser,
			Origin: wire.Origin{Run: kernel.RunID(fmt.Sprintf("r%d", i))},
			Parts:  wire.Parts{wire.Image{Key: key, Mime: "image/png"}},
		})
	}
	// Build 60 distinct turns: zero prefix drift from turn 1 through 60.
	for i := range VisionMaxImages {
		addTurn(i, fmt.Sprintf("u/o1/img-%d.png", i))
	}
	r60 := ProjectContextImages(ImageProjectionInput{
		Mode: ProjectVisionChat, CurrentRun: "r59", Entries: timeline(nodes...), Body: shownOf(nodes), ImageSizes: sizes,
	})
	if sentImageCount(nodes, r60) != VisionMaxImages {
		t.Fatalf("turn 60 sent %d images, want %d", sentImageCount(nodes, r60), VisionMaxImages)
	}
	// Cross-run stability: identical deliverable nodes under a different CurrentRun produce identical projection.
	r60OtherRun := ProjectContextImages(ImageProjectionInput{
		Mode: ProjectVisionChat, CurrentRun: "r_later", Entries: timeline(nodes...), Body: shownOf(nodes), ImageSizes: sizes,
	})
	for i := range nodes {
		if !slices.Equal(partsOf(nodes, r60.Entries[i]), partsOf(nodes, r60OtherRun.Entries[i])) {
			t.Fatalf("entry %d depended on CurrentRun", i)
		}
	}

	// Turn 61 triggers overflow #1: oldest 41 fold (0..40), retaining 20 (41..60).
	addTurn(60, "u/o1/img-60.png")
	r61 := ProjectContextImages(ImageProjectionInput{
		Mode: ProjectVisionChat, CurrentRun: "r60", Entries: timeline(nodes...), Body: shownOf(nodes), ImageSizes: sizes,
	})
	if sentImageCount(nodes, r61) != VisionRetainImages {
		t.Fatalf("turn 61 sent %d images, want %d", sentImageCount(nodes, r61), VisionRetainImages)
	}
	prefixAfterCut1 := make([][]string, 41)
	for i := range 41 {
		prefixAfterCut1[i] = partsOf(nodes, r61.Entries[i])
	}

	// Turns 62..100 (40 more images) stay under 60: zero prefix drift on 0..60.
	for i := 61; i < 100; i++ {
		addTurn(i, fmt.Sprintf("u/o1/img-%d.png", i))
	}
	r100 := ProjectContextImages(ImageProjectionInput{
		Mode: ProjectVisionChat, CurrentRun: "r99", Entries: timeline(nodes...), Body: shownOf(nodes), ImageSizes: sizes,
	})
	if sentImageCount(nodes, r100) != VisionMaxImages-1 {
		t.Fatalf("turn 100 sent %d images, want %d", sentImageCount(nodes, r100), VisionMaxImages-1)
	}
	for i := range 61 {
		if !slices.Equal(partsOf(nodes, r61.Entries[i]), partsOf(nodes, r100.Entries[i])) {
			t.Fatalf("entry %d drifted between turn 61 and turn 100", i)
		}
	}

	// Turn 102 crosses 60 again (20 + 41 = 61): overflow #2 leaves 0..40 byte-for-byte identical.
	addTurn(100, "u/o1/img-100.png")
	addTurn(101, "u/o1/img-101.png")
	r102 := ProjectContextImages(ImageProjectionInput{
		Mode: ProjectVisionChat, CurrentRun: "r101", Entries: timeline(nodes...), Body: shownOf(nodes), ImageSizes: sizes,
	})
	if sentImageCount(nodes, r102) != VisionRetainImages {
		t.Fatalf("turn 102 sent %d images, want %d", sentImageCount(nodes, r102), VisionRetainImages)
	}
	for i := range 41 {
		if !slices.Equal(prefixAfterCut1[i], partsOf(nodes, r102.Entries[i])) {
			t.Fatalf("already-folded entry %d changed on second overflow: %q vs %q", i, partsOf(nodes, r102.Entries[i]), prefixAfterCut1[i])
		}
	}
}

func TestVisionPoolRecencyByLastOccurrence(t *testing.T) {
	t.Parallel()
	// Upload img-0 at turn 0, 54 distinct images (1..54), re-upload img-0 at turn 55,
	// then 6 more distinct images (56..61) -> 61 distinct images triggers overflow!
	// Turn 55 carries img-0 inside the retained 20-image suffix, so turn 55 is
	// promoted to pixel bearer with eternal "same image as attachment:/u0/0" label
	// while turn 0 is folded to a plain note.
	var nodes []wire.Node
	sizes := make(map[string]int64)
	add := func(i int, key string) {
		sizes[key] = 50 << 10
		nodes = append(nodes, wire.Node{
			ID:     kernel.NodeID(fmt.Sprintf("u%d", i)),
			Role:   wire.RoleUser,
			Origin: wire.Origin{Run: kernel.RunID(fmt.Sprintf("r%d", i))},
			Parts:  wire.Parts{wire.Image{Key: key, Mime: "image/png"}},
		})
	}
	for i := range 55 {
		add(i, fmt.Sprintf("u/o1/img-%d.png", i))
	}
	add(55, "u/o1/img-0.png")
	for i := 56; i < 62; i++ {
		add(i, fmt.Sprintf("u/o1/img-%d.png", i))
	}
	res := ProjectContextImages(ImageProjectionInput{
		Mode: ProjectVisionChat, CurrentRun: "r61", Entries: timeline(nodes...), Body: shownOf(nodes), ImageSizes: sizes,
	})
	if len(imagePartsOf(res.Entries[0].Node)) != 0 {
		t.Fatalf("turn 0 should be evicted: %+v", res.Entries[0])
	}
	if imgs := imagePartsOf(res.Entries[55].Node); len(imgs) != 1 || imgs[0].Key != "u/o1/img-0.png" {
		t.Fatalf("turn 55 re-upload should survive overflow as pixel bearer: %+v", res.Entries[55])
	}
	if got := textOf(res.Entries[55].Node); !strings.Contains(got, "same image as attachment:/u0/0") {
		t.Fatalf("promoted turn 55 label = %q, want eternal same-image-as link to u0/0", got)
	}
	if sentImageCount(nodes, res) != VisionRetainImages {
		t.Fatalf("sent %d images, want %d", sentImageCount(nodes, res), VisionRetainImages)
	}
}

func TestAgentLazyReadEnforcesVisionPoolWatermark(t *testing.T) {
	t.Parallel()
	var nodes []wire.Node
	sizes := make(map[string]int64)
	for i := range 61 {
		key := fmt.Sprintf("u/o1/aimg-%d.png", i)
		sizes[key] = 50 << 10
		if i%2 == 0 {
			nodes = append(nodes, wire.Node{
				ID:     kernel.NodeID(fmt.Sprintf("u%d", i)),
				Role:   wire.RoleUser,
				Origin: wire.Origin{Run: kernel.RunID(fmt.Sprintf("r%d", i))},
				Parts:  wire.Parts{wire.Image{Key: key, Mime: "image/png"}},
			})
		} else {
			nodes = append(nodes, wire.Node{
				ID:     kernel.NodeID(fmt.Sprintf("t%d", i)),
				Role:   wire.RoleTool,
				Origin: wire.Origin{Run: kernel.RunID(fmt.Sprintf("r%d", i))},
				Parts: wire.Parts{
					wire.ToolResult{CallID: fmt.Sprintf("c%d", i), Name: toolsdomain.ToolRead, Content: "loaded", Status: wire.ToolOK},
					wire.Image{Key: key, Mime: "image/png"},
				},
			})
		}
	}
	res := ProjectContextImages(ImageProjectionInput{
		Mode: ProjectAgentLazyRead, CurrentRun: "r60", Entries: timeline(nodes...), Body: shownOf(nodes), ImageSizes: sizes,
	})
	if sentImageCount(nodes, res) != VisionRetainImages {
		t.Fatalf("ProjectAgentLazyRead 61 images sent %d, want %d", sentImageCount(nodes, res), VisionRetainImages)
	}
	for i := range 41 {
		if len(imagePartsOf(projectedNode(nodes, res.Entries[i]))) != 0 {
			t.Fatalf("entry %d should be folded below cutPos", i)
		}
	}
	for i := 41; i < 61; i++ {
		if len(imagePartsOf(projectedNode(nodes, res.Entries[i]))) != 1 {
			t.Fatalf("entry %d should retain pixels above cutPos", i)
		}
	}
}

func TestProjectVisionChatOversizedSingleImage(t *testing.T) {
	t.Parallel()
	nodes := []wire.Node{
		{ID: "a_big", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.Image{Key: "u/o1/huge.png", Mime: "image/png"},
		}},
		{ID: "a_ok", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r2"}, Parts: wire.Parts{
			wire.Image{Key: "u/o1/small.png", Mime: "image/png"},
		}},
		{ID: "u_cur", Role: wire.RoleUser, Origin: wire.Origin{Run: "r3"}, Parts: wire.Parts{
			wire.Text{Text: "look"},
		}},
	}
	sizes := map[string]int64{
		"u/o1/huge.png":  33 << 20, // over the 32 MiB MaxFitSourceBytes limit
		"u/o1/small.png": 500 << 10,
	}

	// Without public URLs the historical image over 32 MiB degrades to an explanatory note.
	inlineRes := ProjectContextImages(ImageProjectionInput{
		Mode:       ProjectVisionChat,
		CurrentRun: "r3",
		Entries:    timeline(nodes...),
		Body:       shownOf(nodes),
		ImageSizes: sizes,
	})
	if inlineRes.OversizedCount != 1 {
		t.Fatalf("OversizedCount = %d, want 1", inlineRes.OversizedCount)
	}
	if !inlineRes.Entries[0].Modified || len(imagePartsOf(inlineRes.Entries[0].Node)) != 0 ||
		!strings.Contains(textOf(inlineRes.Entries[0].Node), "attachment:/a_big/0") ||
		!strings.Contains(textOf(inlineRes.Entries[0].Node), "32 MiB") ||
		strings.Contains(textOf(inlineRes.Entries[0].Node), "10 MiB") ||
		strings.Contains(textOf(inlineRes.Entries[0].Node), "Read(") {
		t.Fatalf("oversized image should degrade gracefully without 10 MiB / Read wording: %+v", inlineRes.Entries[0])
	}
	if inlineRes.Entries[1].Modified {
		t.Fatalf("normal-sized image must stay unmodified")
	}

	// A model that takes links skips Step A's oversized degradation and keeps
	// the historical image part (OversizedCount == 0, Step C budgets capped at
	// MaxInlineFitBytes so deliverable history images are not folded).
	pubRes := ProjectContextImages(ImageProjectionInput{
		Mode:        ProjectVisionChat,
		CurrentRun:  "r3",
		LinksImages: true,
		Entries:     timeline(nodes...),
		Body:        shownOf(nodes),
		ImageSizes:  sizes,
	})
	if pubRes.OversizedCount != 0 || len(imagePartsOf(projectedNode(nodes, pubRes.Entries[0]))) != 1 {
		t.Fatalf("a model that links images must keep the historical image: count=%d entry=%+v",
			pubRes.OversizedCount, pubRes.Entries[0])
	}

	// A current-turn photo over the limit goes out as sent, adding no notice
	// of its own; only the historical image degrades.
	photoNodes := []wire.Node{nodes[0], {ID: "u_photo", Role: wire.RoleUser, Origin: wire.Origin{Run: "r3"}, Parts: wire.Parts{
		wire.Text{Text: "what is this?"},
		wire.Image{Key: "u/o1/photo.jpg", Mime: "image/jpeg"},
	}}}
	photoRes := ProjectContextImages(ImageProjectionInput{
		Mode:       ProjectVisionChat,
		CurrentRun: "r3",
		Entries:    timeline(photoNodes...),
		Body:       shownOf(photoNodes),
		ImageSizes: map[string]int64{"u/o1/huge.png": 33 << 20, "u/o1/photo.jpg": 34 << 20},
	})
	if photoRes.Err != nil || photoRes.OversizedCount != 1 || !photoRes.Entries[0].Modified ||
		len(imagePartsOf(projectedNode(photoNodes, photoRes.Entries[1]))) != 1 {
		t.Fatalf("current-turn photo should be kept, history degraded: err=%v count=%d entries=%+v",
			photoRes.Err, photoRes.OversizedCount, photoRes.Entries)
	}

	// Tool images always inline, so one over 32 MiB degrades even with
	// public URLs.
	toolNodes := []wire.Node{
		{ID: "t_big", Role: wire.RoleTool, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.ToolResult{CallID: "c1", Name: toolsdomain.ToolRead, Content: "loaded", Status: wire.ToolOK},
			wire.Image{Key: "u/o1/tool_big.png", Mime: "image/png"},
		}},
		{ID: "u_next", Role: wire.RoleUser, Origin: wire.Origin{Run: "r2"}, Parts: wire.Parts{wire.Text{Text: "next"}}},
	}
	toolRes := ProjectContextImages(ImageProjectionInput{
		Mode:        ProjectVisionChat,
		CurrentRun:  "r2",
		LinksImages: true,
		Entries:     timeline(toolNodes...),
		Body:        shownOf(toolNodes),
		ImageSizes:  map[string]int64{"u/o1/tool_big.png": 33 << 20},
	})
	if toolRes.OversizedCount != 1 || !toolRes.Entries[0].Modified {
		t.Fatalf("oversized tool image degrades even when the model links images: %+v", toolRes)
	}

	// Missing historical image degrades without inflating OversizedCount, and
	// compaction (CurrentRun not in sliced Body) degrades the last historical
	// user node instead of treating it as the current turn.
	compactNodes := []wire.Node{
		{ID: "u_old", Role: wire.RoleUser, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.Text{Text: "old"},
			wire.Image{Key: "u/o1/gone.png", Mime: "image/png"},
		}},
	}
	compactRes := ProjectContextImages(ImageProjectionInput{
		Mode:          ProjectVisionChat,
		CurrentRun:    "r2",
		Entries:       timeline(compactNodes...),
		Body:          shownOf(compactNodes),
		MissingImages: map[string]bool{"u/o1/gone.png": true},
	})
	if compactRes.OversizedCount != 0 || !compactRes.Entries[0].Modified || len(imagePartsOf(compactRes.Entries[0].Node)) != 0 {
		t.Fatalf("missing historical image in compaction should degrade with OversizedCount=0: %+v", compactRes)
	}

	// Exact 32 MiB padded base64 must not round up to 32 MiB + 1.
	const exact32MiB int64 = 32 << 20
	exact32B64Len := ((exact32MiB + 2) / 3) * 4
	exact32Padded := strings.Repeat("A", int(exact32B64Len)-1) + "="
	if got := kernel.Base64DecodedLen(exact32Padded); got != exact32MiB {
		t.Fatalf("kernel.Base64DecodedLen(exact 32 MiB padded) = %d, want %d", got, exact32MiB)
	}

	// In Agent Lazy Read with HasCloudPull=true, oversized (>32 MiB) historical
	// and quoted stored images guide to cloud_pull without inflating OversizedCount;
	// DisableReadHint=true (compaction) suppresses cloud_pull guidance.
	agentNodes := []wire.Node{
		{ID: "u_big", Role: wire.RoleUser, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.Text{Text: "big"},
			wire.Image{Key: "u/o1/huge40.png", Mime: "image/png"},
		}},
		{ID: "t_big", Role: wire.RoleTool, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.ToolResult{CallID: "c1", Name: toolsdomain.ToolRead, Content: "tool output", Status: wire.ToolOK},
			wire.Image{Key: "u/o1/huge40_tool.png", Mime: "image/png"},
		}},
		{ID: "u_quote", Role: wire.RoleUser, Origin: wire.Origin{Run: "r2"}, Parts: wire.Parts{
			wire.Text{Text: "recheck"},
			wire.Image{Key: "u/o1/huge40.png", Mime: "image/png", QuotedRef: resourceuri.AttachmentRef{Node: "u_big", Index: 0}},
		}},
	}
	pullRes := ProjectContextImages(ImageProjectionInput{
		Mode:         ProjectAgentLazyRead,
		CurrentRun:   "r2",
		HasCloudPull: true,
		Entries:      timeline(agentNodes...),
		Body:         shownOf(agentNodes),
		ImageSizes:   map[string]int64{"u/o1/huge40.png": 40 << 20, "u/o1/huge40_tool.png": 40 << 20},
	})
	if pullRes.OversizedCount != 0 {
		t.Fatalf("pullable OversizedCount = %d, want 0", pullRes.OversizedCount)
	}
	if !strings.Contains(textOf(pullRes.Entries[0].Node), `cloud_pull(path="attachment:/u_big/0")`) {
		t.Fatalf("historical oversized note = %q, want cloud_pull hint", textOf(pullRes.Entries[0].Node))
	}
	if tr, _ := pullRes.Entries[1].Node.Result(); !strings.Contains(tr.Content, `cloud_pull(path="attachment:/t_big/0")`) {
		t.Fatalf("tool oversized note = %q, want cloud_pull hint", tr.Content)
	}
	if !strings.Contains(textOf(pullRes.Entries[2].Node), `cloud_pull(path="attachment:/u_big/0")`) {
		t.Fatalf("quoted oversized note = %q, want cloud_pull hint naming root ref", textOf(pullRes.Entries[2].Node))
	}

	for _, disabled := range []bool{true, false} {
		vision := ProjectContextImages(ImageProjectionInput{
			Mode: ProjectVisionChat, CurrentRun: "r2", HasCloudPull: true, DisableReadHint: disabled,
			Entries: timeline(agentNodes...), Body: shownOf(agentNodes), ImageSizes: map[string]int64{"u/o1/huge40.png": 40 << 20, "u/o1/huge40_tool.png": 40 << 20},
		})
		wantCount := 0
		if disabled {
			wantCount = 2
		}
		if vision.OversizedCount != wantCount || strings.Contains(textOf(vision.Entries[0].Node), `cloud_pull(path="attachment:/u_big/0")`) == disabled {
			t.Fatalf("vision hints suppressed=%v count=%d note=%q", disabled, vision.OversizedCount, textOf(vision.Entries[0].Node))
		}
	}
	compactPullRes := ProjectContextImages(ImageProjectionInput{
		Mode:            ProjectAgentLazyRead,
		CurrentRun:      "r2",
		HasCloudPull:    true,
		DisableReadHint: true,
		Entries:         timeline(agentNodes...),
		Body:            shownOf(agentNodes),
		ImageSizes:      map[string]int64{"u/o1/huge40.png": 40 << 20, "u/o1/huge40_tool.png": 40 << 20},
	})
	if strings.Contains(textOf(compactPullRes.Entries[0].Node), "cloud_pull") ||
		strings.Contains(textOf(compactPullRes.Entries[2].Node), "cloud_pull") {
		t.Fatalf("compaction must suppress cloud_pull hints: e0=%q e2=%q",
			textOf(compactPullRes.Entries[0].Node), textOf(compactPullRes.Entries[2].Node))
	}
}

// A missing historical image becomes a note whether or not the model takes
// links, in both modes that send pixels: neither a link nor inlining can
// deliver it, and failing would fail every later turn of the branch. A
// missing image in the user's current turn goes out as sent, for the model
// layer to report.
func TestMissingHistoryImageDegradesOnEveryRoute(t *testing.T) {
	t.Parallel()
	nodes := []wire.Node{
		{ID: "u_old", Role: wire.RoleUser, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.Text{Text: "old"},
			wire.Image{Key: "u/o1/gone_u.png", Mime: "image/png"},
		}},
		{ID: "t_old", Role: wire.RoleTool, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.ToolResult{CallID: "c1", Name: toolsdomain.ToolRead, Content: "loaded", Status: wire.ToolOK},
			wire.Image{Key: "u/o1/gone_t.png", Mime: "image/png"},
		}},
		{ID: "u_cur", Role: wire.RoleUser, Origin: wire.Origin{Run: "r2"}, Parts: wire.Parts{
			wire.Text{Text: "and this"},
			wire.Image{Key: "u/o1/gone_c.png", Mime: "image/png"},
		}},
	}
	missing := map[string]bool{"u/o1/gone_u.png": true, "u/o1/gone_t.png": true, "u/o1/gone_c.png": true}
	for _, mode := range []ImageProjectionMode{ProjectVisionChat, ProjectAgentLazyRead} {
		for _, links := range []bool{false, true} {
			t.Run(fmt.Sprintf("mode %d links %v", mode, links), func(t *testing.T) {
				res := ProjectContextImages(ImageProjectionInput{
					Mode:          mode,
					CurrentRun:    "r2",
					LinksImages:   links,
					Entries:       timeline(nodes...),
					Body:          shownOf(nodes),
					MissingImages: missing,
				})
				if res.Err != nil || res.OversizedCount != 0 {
					t.Fatalf("err = %v, OversizedCount = %d; want nil, 0", res.Err, res.OversizedCount)
				}
				if got := partsOf(nodes, res.Entries[0]); !slices.Equal(got, []string{
					"text: old\n[image attachment:/u_old/0 | omitted: image file is no longer available]"}) {
					t.Fatalf("historical user image = %q, want the missing note", got)
				}
				tool := projectedNode(nodes, res.Entries[1])
				if r, _ := tool.Result(); len(imagePartsOf(tool)) != 0 ||
					r.Content != "loaded\n[image attachment:/t_old/0 | omitted: image file is no longer available]" {
					t.Fatalf("historical tool image = %+v, want the missing note", tool)
				}
				if imgs := imagePartsOf(projectedNode(nodes, res.Entries[2])); len(imgs) != 1 || imgs[0].Key != "u/o1/gone_c.png" {
					t.Fatalf("current-turn image = %+v, want it sent as the user sent it", imgs)
				}
			})
		}
	}
}

func TestMissingLinkOnAnsweredTurnKeepsDeliveryPolicy(t *testing.T) {
	nodes := []wire.Node{{ID: "u", Role: wire.RoleUser, Origin: wire.Origin{Run: "prior"}, Parts: wire.Parts{wire.Image{Key: "image"}}}}
	for _, mode := range []ImageProjectionMode{ProjectVisionChat, ProjectAgentLazyRead} {
		res := ProjectContextImages(ImageProjectionInput{
			Mode: mode, CurrentRun: "regen", AllowHistoricalAnchor: true, LinksImages: true, Entries: timeline(nodes...), Body: shownOf(nodes),
			MissingImages: map[string]bool{"image": true},
		})
		// Labeling a retained user attachment also marks the node modified.
		if len(res.Entries) != 1 || !res.Entries[0].Modified {
			t.Fatalf("mode %d: want one labeled user message: %+v", mode, res.Entries)
		}
		parts := res.Entries[0].Node.Parts
		if len(parts) != 2 || parts[0] != (wire.Text{Text: "[image attachment:/u/0 | user attachment]"}) || parts[1] != (wire.Image{Key: "image"}) {
			t.Fatalf("mode %d: want the label and original attachment, got %+v", mode, parts)
		}
	}
}
