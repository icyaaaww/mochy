package loop

import (
	"encoding/json"
	"errors"
	"strings"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Vision pool read-time projection high/low watermarks. When the active pixel
// window exceeds VisionMaxImages or VisionMaxPayloadBytes, the cut advances to
// retain at most VisionRetainImages (1/3) and VisionRetainPayloadBytes (1/3)
// so prompt prefixes stay cache-stable for long stretches between evictions.
const (
	VisionMaxImages          = 60
	VisionMaxPayloadBytes    = 16 << 20
	VisionRetainImages       = VisionMaxImages / 3
	VisionRetainPayloadBytes = VisionMaxPayloadBytes / 3
)

// ErrMissingPureImageTurn reports that a pure-image run has no admitted user
// node belonging to the current run (preventing accidental redraw of an
// earlier turn's prompt).
var ErrMissingPureImageTurn = errors.New("loop: pure-image run has no admitted user turn")

// ImageProjectionMode selects the stateless Stage 1 read-time image projection
// strategy for one model request.
type ImageProjectionMode int

const (
	// ProjectVisionChat sends images as pixels through the unified causal
	// high/low-watermark pool (60 -> 20 images, 16 MiB -> 16 MiB / 3): the
	// earliest occurrence in the active window keeps pixels and later
	// duplicates fold causally without mutating earlier turns.
	ProjectVisionChat ImageProjectionMode = iota
	// ProjectPureImage drops all prior history and sends only the admitted
	// user turn as the user sent it: its text and its images in order, no
	// note of ours.
	ProjectPureImage
	// ProjectTextOnly folds every image to a note naming it.
	ProjectTextOnly
	// ProjectAgentLazyRead is for a run whose model sees images and can Read
	// attachment references. The model's own images and user-quoted images
	// fold to notes (with Read hints for quotes), display-only generate_image
	// pixels drop, and all remaining user uploads and Read copies share the
	// same 60 -> 20 causal watermark pool as ProjectVisionChat.
	ProjectAgentLazyRead
)

// ImageProjectionInput is the pure input to ProjectContextImages.
type ImageProjectionInput struct {
	Mode                  ImageProjectionMode
	CurrentRun            kernel.RunID
	AllowHistoricalAnchor bool
	// LinksImages applies to stored images outside tool results, except for
	// keys the store cannot link, such as private legacy attachments.
	LinksImages      bool
	InlineOnlyImages map[string]bool
	// DisableReadHint suppresses Read("attachment:/...") hints on folded quoted
	// images (used by compaction summaries where tool calls are forbidden).
	DisableReadHint bool
	// HasCloudPull reports whether cloud_pull is active in this run (and tool
	// hints are enabled) so >32 MiB stored/quoted images direct the model to
	// cloud_pull instead of dead-end omissions.
	HasCloudPull       bool
	Entries            []wire.PathEntry
	Body               []Shown
	ImageSizes         map[string]int64
	MissingImages      map[string]bool
	DeletedAttachments map[string]bool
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
	imgDegradeMissing
	imgQuotedOversized
	imgQuotedMissing
	imgDegradeDeleted
	fileDegradeNote
)

type partPlan struct {
	action imageAction
	sameAs string
}

type imgOcc struct {
	bodyIdx   int
	partIdx   int
	identity  string
	wireBytes int64
	sameAs    string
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
		return projectVisionPool(in, true)
	default:
		return projectVisionPool(in, false)
	}
}

func (in ImageProjectionInput) isDeleted(nodeID kernel.NodeID, attachIdx int, fileID, key string) bool {
	if len(in.DeletedAttachments) == 0 {
		return false
	}
	if nodeID != "" && in.DeletedAttachments[resourceuri.FormatAttachment(nodeID, attachIdx)] {
		return true
	}
	if fileID != "" && in.DeletedAttachments[fileID] {
		return true
	}
	return key != "" && in.DeletedAttachments[key]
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
		plans := deletedPlansFor(in, n)
		if len(plans) > 0 {
			return ImageProjectionResult{
				Entries: []ProjectedEntry{{Shown: s, Modified: true, Node: applyImageActions(n, plans, false, false)}},
			}
		}
		return ImageProjectionResult{
			Entries: []ProjectedEntry{{Shown: s, Modified: false}},
		}
	}
	return ImageProjectionResult{Err: ErrMissingPureImageTurn}
}

func deletedPlansFor(in ImageProjectionInput, n wire.Node) map[int]partPlan {
	if len(in.DeletedAttachments) == 0 {
		return nil
	}
	var plans map[int]partPlan
	attach := wire.AttachmentIndices(n.Parts)
	for pIdx, p := range n.Parts {
		switch v := p.(type) {
		case wire.Image:
			if in.isDeleted(n.ID, attach[pIdx], v.FileID, v.Key) {
				if plans == nil {
					plans = make(map[int]partPlan)
				}
				plans[pIdx] = partPlan{action: imgDegradeDeleted}
			}
		case wire.File:
			if in.isDeleted(n.ID, attach[pIdx], v.FileID, v.Key) {
				if plans == nil {
					plans = make(map[int]partPlan)
				}
				plans[pIdx] = partPlan{action: imgDegradeDeleted}
			}
		}
	}
	return plans
}

func projectTextOnly(in ImageProjectionInput) ImageProjectionResult {
	pullHint := in.HasCloudPull && !in.DisableReadHint
	entries := make([]ProjectedEntry, len(in.Body))
	for i, s := range in.Body {
		n, ok := mediaNodeOf(in, s)
		if !ok {
			entries[i] = ProjectedEntry{Shown: s}
			continue
		}
		fold := imgFoldRef
		if isDisplayOnlyToolNode(n) {
			fold = imgDropDisplayOnly
		}
		attach := wire.AttachmentIndices(n.Parts)
		plans := make(map[int]partPlan)
		for pIdx, p := range n.Parts {
			switch v := p.(type) {
			case wire.Image:
				if in.isDeleted(n.ID, attach[pIdx], v.FileID, v.Key) {
					plans[pIdx] = partPlan{action: imgDegradeDeleted}
				} else {
					plans[pIdx] = partPlan{action: fold}
				}
			case wire.File:
				if in.isDeleted(n.ID, attach[pIdx], v.FileID, v.Key) {
					plans[pIdx] = partPlan{action: imgDegradeDeleted}
				} else if v.Internal || n.Role == wire.RoleTool {
					plans[pIdx] = partPlan{action: imgDropDisplayOnly}
				} else if shouldDegradeFile(v, in.ImageSizes, in.LinksImages) {
					plans[pIdx] = partPlan{action: fileDegradeNote}
				}
			}
		}
		entries[i] = projectNode(s, n, plans, false, pullHint)
	}
	return ImageProjectionResult{Entries: entries}
}

func lastUserBodyIndex(in ImageProjectionInput) int {
	for i := len(in.Body) - 1; i >= 0; i-- {
		s := in.Body[i]
		if s.Kind != ShowNode {
			continue
		}
		n, ok := in.Entries[s.Index].Entry.(wire.Node)
		if ok && n.Role == wire.RoleUser && !wire.IsNotice(n.Display) {
			return i
		}
	}
	return -1
}

func isCurrentUserNode(in ImageProjectionInput, bodyIdx, lastUserIdx int, n wire.Node) bool {
	if n.Role != wire.RoleUser || wire.IsNotice(n.Display) {
		return false
	}
	if in.CurrentRun != "" {
		return n.Origin.Run == in.CurrentRun
	}
	return bodyIdx == lastUserIdx
}

func (in ImageProjectionInput) mustInline(role wire.Role, key string) bool {
	return !in.LinksImages || role == wire.RoleTool || key == "" || in.InlineOnlyImages[key]
}

// A continue or regeneration has no new user node. Leave delivery of
// the last question on link-capable routes to the existing request path.
func (in ImageProjectionInput) missing(img wire.Image, bodyIdx, lastUserIdx int, mustInline bool) bool {
	if in.AllowHistoricalAnchor && bodyIdx == lastUserIdx && !mustInline && !(in.Mode == ProjectAgentLazyRead && isQuoted(img)) {
		return false
	}
	return img.Key != "" && in.MissingImages[img.Key]
}

// degradeAction is what becomes of a stored image outside the user's
// current turn that cannot reach the model: a missing one always becomes a
// note, since neither inlining nor a link can deliver it and failing would
// fail every later turn of the branch too; one over MaxFitSourceBytes only
// when it must be inlined.
func degradeAction(missing, mustInline bool, raw int64) imageAction {
	switch {
	case missing:
		return imgDegradeMissing
	case mustInline && raw > filesdomain.MaxFitSourceBytes:
		return imgDegradeOversized
	}
	return imgKeep
}

// projectVisionPool implements the unified causal forward watermark pool for
// ProjectVisionChat (agentLazy=false) and ProjectAgentLazyRead (agentLazy=true).
func projectVisionPool(in ImageProjectionInput, agentLazy bool) ImageProjectionResult {
	lastUserIdx := lastUserBodyIndex(in)
	pureRuns := collectPureImageRuns(in.Entries)
	originKey := wire.OriginLookup(in.Entries)
	pullHint := in.HasCloudPull && !in.DisableReadHint
	quoteHint := agentLazy && !in.DisableReadHint

	byBody := make(map[int]map[int]partPlan)
	rootRef := make(map[string]string)
	var poolNodes []poolNode
	oversized := 0

	setPlan := func(bodyIdx, partIdx int, plan partPlan) {
		m := byBody[bodyIdx]
		if m == nil {
			m = make(map[int]partPlan)
			byBody[bodyIdx] = m
		}
		m[partIdx] = plan
	}

	for bodyIdx, s := range in.Body {
		n, ok := mediaNodeOf(in, s)
		if !ok {
			continue
		}
		isCurrent := isCurrentUserNode(in, bodyIdx, lastUserIdx, n)
		pureInput := n.Role == wire.RoleUser && n.Origin.Run != "" && n.Origin.Run != in.CurrentRun && pureRuns[n.Origin.Run]
		displayOnly := isDisplayOnlyToolNode(n)
		attach := wire.AttachmentIndices(n.Parts)
		var nodeOccs []imgOcc

		for pIdx, p := range n.Parts {
			switch v := p.(type) {
			case wire.File:
				if in.isDeleted(n.ID, attach[pIdx], v.FileID, v.Key) {
					setPlan(bodyIdx, pIdx, partPlan{action: imgDegradeDeleted})
					continue
				}
				if v.Internal || n.Role == wire.RoleTool {
					setPlan(bodyIdx, pIdx, partPlan{action: imgDropDisplayOnly})
					continue
				}
				if shouldDegradeFile(v, in.ImageSizes, in.LinksImages) {
					setPlan(bodyIdx, pIdx, partPlan{action: fileDegradeNote})
				}
				continue
			case wire.Image:
				img := v
				if in.isDeleted(n.ID, attach[pIdx], img.FileID, img.Key) {
					setPlan(bodyIdx, pIdx, partPlan{action: imgDegradeDeleted})
					continue
				}
				raw, wireSz := imageByteSizes(img, in.ImageSizes)
				mustInline := in.mustInline(n.Role, img.Key)
				missing := in.missing(img, bodyIdx, lastUserIdx, mustInline)

				if pre, handled := prePoolAction(n, img, agentLazy, displayOnly, pureInput, isCurrent, mustInline, raw, missing); handled {
					if pre == imgDegradeOversized && (!pullHint || img.Key == "") {
						oversized++
					}
					setPlan(bodyIdx, pIdx, partPlan{action: pre})
					continue
				}

				identity := wire.ImageOriginKey(n.ID, attach[pIdx], img, originKey)
				ref := (imageNote{node: n, attach: attach[pIdx], img: img}).ref()
				sameAs := ""
				if prev, exists := rootRef[identity]; exists {
					sameAs = prev
				} else if ref != unaddressableImage {
					rootRef[identity] = ref
				}
				nodeOccs = append(nodeOccs, imgOcc{
					bodyIdx:   bodyIdx,
					partIdx:   pIdx,
					identity:  identity,
					wireBytes: wireSz,
					sameAs:    sameAs,
				})
			}
		}
		if len(nodeOccs) > 0 {
			poolNodes = append(poolNodes, poolNode{bodyIdx: bodyIdx, occs: nodeOccs})
		}
	}

	// Simulate node-by-node forward arrivals independent of CurrentRun so
	// prefix evictions occur only when crossing high watermarks (60 images /
	// 16 MiB) and drop directly to the 1/3 low watermark (20 images / 16 MiB / 3).
	cutPos := computeWatermarkCut(poolNodes)

	seenActive := make(map[string]bool)
	for _, nd := range poolNodes {
		for _, o := range nd.occs {
			act := imgFoldRef
			if o.bodyIdx >= cutPos && !seenActive[o.identity] {
				seenActive[o.identity] = true
				act = imgKeep
			}
			setPlan(o.bodyIdx, o.partIdx, partPlan{action: act, sameAs: o.sameAs})
		}
	}

	entries := make([]ProjectedEntry, len(in.Body))
	for i, s := range in.Body {
		plans, ok := byBody[i]
		if !ok {
			entries[i] = ProjectedEntry{Shown: s}
			continue
		}
		n, _ := in.Entries[s.Index].Entry.(wire.Node)
		entries[i] = projectNode(s, n, plans, quoteHint, pullHint)
	}
	return ImageProjectionResult{Entries: entries, OversizedCount: oversized}
}

func prePoolAction(n wire.Node, img wire.Image, agentLazy, displayOnly, pureInput, isCurrent, mustInline bool, raw int64, missing bool) (imageAction, bool) {
	if displayOnly {
		return imgDropDisplayOnly, true
	}
	if pureInput {
		return imgFoldRef, true
	}
	if agentLazy && n.Role == wire.RoleAssistant {
		return imgFoldRef, true
	}
	if agentLazy && n.Role == wire.RoleUser && isQuoted(img) {
		switch {
		case missing:
			return imgQuotedMissing, true
		case raw > filesdomain.MaxFitSourceBytes:
			return imgQuotedOversized, true
		default:
			return imgFoldRef, true
		}
	}
	if !isCurrent {
		if deg := degradeAction(missing, mustInline, raw); deg != imgKeep {
			return deg, true
		}
	}
	return imgKeep, false
}

type poolNode struct {
	bodyIdx int
	occs    []imgOcc
}

func computeWatermarkCut(nodes []poolNode) int {
	if len(nodes) == 0 {
		return 0
	}
	left := 0
	active := make(map[string]int64)
	var activeBytes int64

	for i, nd := range nodes {
		for _, o := range nd.occs {
			if _, ok := active[o.identity]; !ok {
				active[o.identity] = o.wireBytes
				activeBytes += o.wireBytes
			}
		}
		if len(active) <= VisionMaxImages && activeBytes <= VisionMaxPayloadBytes {
			continue
		}
		// Advance left to retain the largest contiguous suffix ending at node i
		// within the 1/3 low watermark (always keeping node i itself).
		kept := make(map[string]int64, VisionRetainImages)
		var keptBytes int64
		for _, o := range nd.occs {
			if _, ok := kept[o.identity]; !ok {
				kept[o.identity] = o.wireBytes
				keptBytes += o.wireBytes
			}
		}
		bestLeft := i
		for j := i - 1; j > left; j-- {
			nextCount := len(kept)
			nextBytes := keptBytes
			var seenInNode map[string]int64
			for _, o := range nodes[j].occs {
				if _, dup := seenInNode[o.identity]; dup {
					continue
				}
				if seenInNode == nil {
					seenInNode = make(map[string]int64, len(nodes[j].occs))
				}
				seenInNode[o.identity] = o.wireBytes
				if prev, exists := kept[o.identity]; exists {
					nextBytes += o.wireBytes - prev
				} else {
					nextCount++
					nextBytes += o.wireBytes
				}
			}
			if nextCount > VisionRetainImages || nextBytes > VisionRetainPayloadBytes {
				break
			}
			for id, sz := range seenInNode {
				kept[id] = sz
			}
			keptBytes = nextBytes
			bestLeft = j
		}
		left = bestLeft
		active = kept
		activeBytes = keptBytes
	}
	if left == 0 {
		return 0
	}
	return nodes[left].bodyIdx
}

// projectNode is the entry of n, the node Body entry s shows, its images
// rewritten by plans (absent: keep). The model's own reply whose images
// all stay goes out untouched: its provider Extras are bound to those
// parts. A user or tool node is rewritten even then, to label the images
// it keeps (labelled). quoteHint says, in the note of a quoted image that
// folds, how to Read it; pullHint directs oversized stored/quoted images to
// cloud_pull when active.
func projectNode(s Shown, n wire.Node, plans map[int]partPlan, quoteHint, pullHint bool) ProjectedEntry {
	changed := labelled(n.Role) && hasWireImage(n.Parts)
	for _, p := range plans {
		changed = changed || p.action != imgKeep
	}
	if !changed {
		return ProjectedEntry{Shown: s}
	}
	return ProjectedEntry{Shown: s, Modified: true, Node: applyImageActions(n, plans, quoteHint, pullHint)}
}

// mediaNodeOf is the node s shows when it holds an image or file attachment.
func mediaNodeOf(in ImageProjectionInput, s Shown) (wire.Node, bool) {
	if s.Kind != ShowNode {
		return wire.Node{}, false
	}
	n, ok := in.Entries[s.Index].Entry.(wire.Node)
	if !ok {
		return wire.Node{}, false
	}
	return n, hasWireMedia(n.Parts)
}

func shouldDegradeFile(f wire.File, sizes map[string]int64, links bool) bool {
	mime := strings.ToLower(strings.TrimSpace(f.Mime))
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	native := mime == "application/pdf" || strings.HasPrefix(mime, "audio/") || strings.HasPrefix(mime, "video/")
	if !native {
		return true
	}
	sz := f.Size
	if sz <= 0 && f.Key != "" && sizes != nil {
		sz = sizes[f.Key]
	}
	return !links && sz > filesdomain.MaxInlineBytes
}

func hasWireMedia(parts wire.Parts) bool {
	for _, p := range parts {
		switch p.(type) {
		case wire.Image, wire.File:
			return true
		}
	}
	return false
}

func imageByteSizes(img wire.Image, sizes map[string]int64) (raw, wireBytes int64) {
	if img.Key == "" && img.Data != "" {
		raw = kernel.Base64DecodedLen(img.Data)
		eff := min(raw, filesdomain.MaxInlineFitBytes)
		if eff == raw {
			return raw, int64(len(img.Data))
		}
		return raw, ((eff + 2) / 3) * 4
	}
	if img.Key != "" && sizes != nil {
		raw = sizes[img.Key]
		if raw > 0 {
			eff := min(raw, filesdomain.MaxInlineFitBytes)
			wireBytes = ((eff + 2) / 3) * 4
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
