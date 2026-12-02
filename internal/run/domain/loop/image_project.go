package loop

import (
	"encoding/json"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Vision Chat read-time projection safety budgets. They only ever fold or
// degrade historical images: current-turn attachments go out as the user sent
// them, and an oversized one is left to the model layer's own media handling.
const (
	VisionMaxImages            = 16
	VisionMaxPayloadBytes      = 16 << 20
	VisionBatchFold            = 8
	VisionMaxSingleInlineBytes = 10 << 20
)

// ErrMissingPureImageTurn reports that a pure-image run has no admitted user
// node belonging to the current run (preventing accidental redraw of an
// earlier turn's prompt).
var ErrMissingPureImageTurn = errors.New("loop: pure-image run has no admitted user turn")

// ImageProjectionMode selects the stateless Stage 1 read-time image projection
// strategy for one model request.
type ImageProjectionMode int

const (
	// ProjectVisionChat sends images as pixels: every occurrence in the
	// current turn, one copy of each historical picture (its newest), up to
	// the Vision Chat safety budget, batch-folding the oldest excess to notes.
	ProjectVisionChat ImageProjectionMode = iota
	// ProjectPureImage drops all prior history and sends only the admitted
	// user turn as the user sent it: its text and its images in order, no
	// note of ours.
	ProjectPureImage
	// ProjectTextOnly folds every image to a note naming it.
	ProjectTextOnly
	// ProjectAgentLazyRead is for a run whose model sees images and can Read
	// attachment references. It decides per image: the model's own images
	// fold to notes, the display-only pixels of generate_image results drop
	// (their receipts name them) and Read copies stay; an image the user
	// quoted folds to a note naming the original and how to Read it, the
	// user's other images stay, unless they were input to an earlier
	// pure-image run.
	ProjectAgentLazyRead
)

// ImageProjectionInput is the pure input to ProjectContextImages.
type ImageProjectionInput struct {
	Mode                  ImageProjectionMode
	CurrentRun            kernel.RunID
	AllowHistoricalAnchor bool
	// LinksImages: the model can take a stored image outside a tool result
	// as a link, so one too large to inline still reaches it.
	LinksImages bool
	Entries     []wire.PathEntry
	Body        []Shown
	ImageSizes  map[string]int64
}

// ProjectedEntry is one Body entry after Stage 1 image projection. When
// Modified is false, the caller reuses the original decoded message untouched
// (preserving provider Extras such as part signatures). When it is true,
// Node is the rewrite, its Extras as stored: its parts changed, so the
// renderer drops those bound to them (wire.Registry.DropPartBound).
type ProjectedEntry struct {
	Shown    Shown
	Modified bool
	Node     wire.Node
}

// ImageProjectionResult is the deterministic output of ProjectContextImages.
type ImageProjectionResult struct {
	Entries        []ProjectedEntry
	OversizedCount int
	Err            error
}

type imageAction int

const (
	imgKeep imageAction = iota
	imgFoldRef
	imgDropDisplayOnly
	imgDegradeOversized
)

type imgOcc struct {
	bodyIdx       int
	partIdx       int
	identity      string
	rawBytes      int64
	wireBytes     int64
	isCurrentTurn bool
	mustInline    bool
	displayOnly   bool
}

// ProjectContextImages applies Stage 1 stateless read-time image projection over
// compiled Body entries without mutating committed history. In every mode but
// ProjectPureImage, an image that folds becomes a note naming it, and an
// image of the user or of a tool that stays is labelled with such a note
// (labelled); the model's own images that stay go out untouched, so their
// provider Extras do too.
func ProjectContextImages(in ImageProjectionInput) ImageProjectionResult {
	switch in.Mode {
	case ProjectPureImage:
		return projectPureImage(in)
	case ProjectTextOnly:
		return projectTextOnly(in)
	case ProjectAgentLazyRead:
		return projectAgentLazyRead(in)
	default:
		return projectVisionChat(in)
	}
}

func projectPureImage(in ImageProjectionInput) ImageProjectionResult {
	for i := len(in.Body) - 1; i >= 0; i-- {
		s := in.Body[i]
		if s.Kind != ShowNode {
			continue
		}
		n, ok := in.Entries[s.Index].Entry.(wire.Node)
		if !ok || n.Role != wire.RoleUser || wire.IsNotice(n.Display) {
			continue
		}
		if in.CurrentRun != "" && !in.AllowHistoricalAnchor && n.Origin.Run != in.CurrentRun {
			continue
		}
		return ImageProjectionResult{
			Entries: []ProjectedEntry{{Shown: s, Modified: false}},
		}
	}
	return ImageProjectionResult{Err: ErrMissingPureImageTurn}
}

func projectTextOnly(in ImageProjectionInput) ImageProjectionResult {
	entries := make([]ProjectedEntry, len(in.Body))
	for i, s := range in.Body {
		n, ok := imageNodeOf(in, s)
		if !ok {
			entries[i] = ProjectedEntry{Shown: s}
			continue
		}
		fold := imgFoldRef
		if isDisplayOnlyToolNode(n) {
			fold = imgDropDisplayOnly
		}
		actions := make(map[int]imageAction)
		for pIdx, p := range n.Parts {
			if _, ok := p.(wire.Image); ok {
				actions[pIdx] = fold
			}
		}
		entries[i] = projectNode(s, n, actions, false)
	}
	return ImageProjectionResult{Entries: entries}
}

func projectAgentLazyRead(in ImageProjectionInput) ImageProjectionResult {
	pureRuns := collectPureImageRuns(in.Entries)
	entries := make([]ProjectedEntry, len(in.Body))
	for i, s := range in.Body {
		n, ok := imageNodeOf(in, s)
		if !ok {
			entries[i] = ProjectedEntry{Shown: s}
			continue
		}
		pureInput := n.Role == wire.RoleUser && n.Origin.Run != "" && n.Origin.Run != in.CurrentRun && pureRuns[n.Origin.Run]
		actions := make(map[int]imageAction)
		for pIdx, p := range n.Parts {
			if img, ok := p.(wire.Image); ok {
				actions[pIdx] = agentImageAction(n, img, pureInput)
			}
		}
		entries[i] = projectNode(s, n, actions, true)
	}
	return ImageProjectionResult{Entries: entries}
}

// agentImageAction is what ProjectAgentLazyRead does with img of n;
// pureInput is n being the user turn of an earlier pure-image run.
func agentImageAction(n wire.Node, img wire.Image, pureInput bool) imageAction {
	switch n.Role {
	case wire.RoleAssistant:
		return imgFoldRef
	case wire.RoleTool:
		if isDisplayOnlyToolNode(n) {
			return imgDropDisplayOnly
		}
	case wire.RoleUser:
		if pureInput || isQuoted(img) {
			return imgFoldRef
		}
	}
	return imgKeep
}

func projectVisionChat(in ImageProjectionInput) ImageProjectionResult {
	lastUserIdx := -1
	for i := len(in.Body) - 1; i >= 0; i-- {
		s := in.Body[i]
		if s.Kind != ShowNode {
			continue
		}
		n, ok := in.Entries[s.Index].Entry.(wire.Node)
		if ok && n.Role == wire.RoleUser && !wire.IsNotice(n.Display) {
			lastUserIdx = i
			break
		}
	}

	originKey := wire.OriginLookup(in.Entries)
	var occs []imgOcc
	for bodyIdx, s := range in.Body {
		if s.Kind != ShowNode {
			continue
		}
		n, ok := in.Entries[s.Index].Entry.(wire.Node)
		if !ok || !hasWireImage(n.Parts) {
			continue
		}
		isCurrent := n.Role == wire.RoleUser && !wire.IsNotice(n.Display) &&
			((in.CurrentRun != "" && n.Origin.Run == in.CurrentRun) || bodyIdx == lastUserIdx)
		displayOnly := isDisplayOnlyToolNode(n)
		attach := wire.AttachmentIndices(n.Parts)
		for pIdx, p := range n.Parts {
			img, ok := p.(wire.Image)
			if !ok {
				continue
			}
			raw, wireSz := imageByteSizes(img, in.ImageSizes)
			occs = append(occs, imgOcc{
				bodyIdx:       bodyIdx,
				partIdx:       pIdx,
				identity:      wire.ImageOriginKey(n.ID, attach[pIdx], img, originKey),
				rawBytes:      raw,
				wireBytes:     wireSz,
				isCurrentTurn: isCurrent,
				mustInline:    !in.LinksImages || n.Role == wire.RoleTool || img.Key == "",
				displayOnly:   displayOnly,
			})
		}
	}

	actions := make([]imageAction, len(occs))
	oversized := 0

	// Step A: a historical image that must be inlined and exceeds the single
	// inline limit degrades to an explanatory text ref plus a notice.
	for i, o := range occs {
		if o.isCurrentTurn || !o.mustInline || o.rawBytes <= VisionMaxSingleInlineBytes {
			continue
		}
		actions[i] = imgDegradeOversized
		oversized++
	}

	// Step B: one pixel copy per logical image. Every current-turn occurrence
	// is kept and claims its image; otherwise the newest historical one wins.
	claimed := make(map[string]bool, len(occs))
	for _, o := range occs {
		if o.isCurrentTurn {
			claimed[o.identity] = true
		}
	}
	for i := len(occs) - 1; i >= 0; i-- {
		o := occs[i]
		if o.isCurrentTurn || actions[i] != imgKeep {
			continue
		}
		if claimed[o.identity] {
			actions[i] = foldAction(o)
			continue
		}
		claimed[o.identity] = true
	}

	// Step C: enforce the image count and payload budget (base64 4/3
	// overhead) by batch-folding the oldest historical images. Current-turn
	// images count against the budget but never fold, so when they alone
	// exceed it every historical image folds and the request still goes out.
	var curCount int
	var curBytes int64
	var histIdxs []int
	var histBytes int64
	for i, o := range occs {
		if actions[i] != imgKeep {
			continue
		}
		if o.isCurrentTurn {
			curCount++
			curBytes += o.wireBytes
		} else {
			histIdxs = append(histIdxs, i)
			histBytes += o.wireBytes
		}
	}
	for len(histIdxs) > 0 && (curCount+len(histIdxs) > VisionMaxImages || curBytes+histBytes > VisionMaxPayloadBytes) {
		batch := min(VisionBatchFold, len(histIdxs))
		for j := range batch {
			idx := histIdxs[j]
			histBytes -= occs[idx].wireBytes
			actions[idx] = foldAction(occs[idx])
		}
		histIdxs = histIdxs[batch:]
	}

	// Step D: rebuild the Body entries holding images (projectNode).
	byBody := make(map[int]map[int]imageAction)
	for i, o := range occs {
		m := byBody[o.bodyIdx]
		if m == nil {
			m = make(map[int]imageAction)
			byBody[o.bodyIdx] = m
		}
		m[o.partIdx] = actions[i]
	}
	entries := make([]ProjectedEntry, len(in.Body))
	for i, s := range in.Body {
		m, ok := byBody[i]
		if !ok {
			entries[i] = ProjectedEntry{Shown: s}
			continue
		}
		n, _ := in.Entries[s.Index].Entry.(wire.Node)
		entries[i] = projectNode(s, n, m, false)
	}
	return ImageProjectionResult{Entries: entries, OversizedCount: oversized}
}

func foldAction(o imgOcc) imageAction {
	if o.displayOnly {
		return imgDropDisplayOnly
	}
	return imgFoldRef
}

// projectNode is the entry of n, the node Body entry s shows, its images
// rewritten by actions (absent: keep). The model's own reply whose images
// all stay goes out untouched: its provider Extras are bound to those
// parts. A user or tool node is rewritten even then, to label the images
// it keeps (labelled). quoteHint says, in the note of a quoted image that
// folds, how to Read it.
func projectNode(s Shown, n wire.Node, actions map[int]imageAction, quoteHint bool) ProjectedEntry {
	changed := labelled(n.Role)
	for _, a := range actions {
		changed = changed || a != imgKeep
	}
	if !changed {
		return ProjectedEntry{Shown: s}
	}
	return ProjectedEntry{Shown: s, Modified: true, Node: applyImageActions(n, actions, quoteHint)}
}

// imageNodeOf is the node s shows when it holds an image.
func imageNodeOf(in ImageProjectionInput, s Shown) (wire.Node, bool) {
	if s.Kind != ShowNode {
		return wire.Node{}, false
	}
	n, ok := in.Entries[s.Index].Entry.(wire.Node)
	if !ok {
		return wire.Node{}, false
	}
	return n, hasWireImage(n.Parts)
}

func imageByteSizes(img wire.Image, sizes map[string]int64) (raw, wireBytes int64) {
	if img.Key == "" && img.Data != "" {
		wireBytes = int64(len(img.Data))
		raw = (wireBytes * 3) / 4
		return raw, wireBytes
	}
	if img.Key != "" && sizes != nil {
		raw = sizes[img.Key]
		if raw > 0 {
			wireBytes = ((raw + 2) / 3) * 4
		}
	}
	return raw, wireBytes
}

func hasWireImage(parts wire.Parts) bool {
	for _, p := range parts {
		if _, ok := p.(wire.Image); ok {
			return true
		}
	}
	return false
}

func isDisplayOnlyToolNode(n wire.Node) bool {
	if n.Role != wire.RoleTool {
		return false
	}
	res, ok := n.Result()
	return ok && res.Name == toolsdomain.ToolGenerateImage
}

func isPureImageUserDisplay(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var d struct {
		PureImage bool `json:"pure_image"`
	}
	return json.Unmarshal(raw, &d) == nil && d.PureImage
}

// collectPureImageRuns are the runs whose user node carries the pure-image
// marker admission writes from the run's frozen model facts.
func collectPureImageRuns(entries []wire.PathEntry) map[kernel.RunID]bool {
	runs := make(map[kernel.RunID]bool)
	for _, e := range entries {
		n, ok := e.Entry.(wire.Node)
		if ok && n.Origin.Run != "" && n.Role == wire.RoleUser && isPureImageUserDisplay(n.Display) {
			runs[n.Origin.Run] = true
		}
	}
	return runs
}
