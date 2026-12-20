package loop

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/runevent"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// A note is the single line of text an image becomes, or is labelled with,
// in a projected request: "[image <ref> | <fields>]". It depends solely on
// committed immutable node fields, so prompt prefixes stay stable across
// rounds, and it never names a reference that would not resolve.

// unaddressableImage names in a note an image no reference reaches: one
// stored only inline, or of a node without an ID.
const unaddressableImage = "(inline, unaddressable)"

// imageNote is img, attachment attach of node, as a note names it. ordinal
// is its place among the images of a user message holding several, from 1
// (0: none), the number the user sees on it and writes as "image 2".
type imageNote struct {
	node    wire.Node
	attach  int
	img     wire.Image
	ordinal int
	sameAs  string
}

// isQuoted reports an image the user quoted from the conversation, as
// opposed to one uploaded, even one that shares its blob.
func isQuoted(img wire.Image) bool { return img.QuotedRef.Format() != "" }

// labelled reports a role whose images that stay are labelled with their
// note. The model's own replies are not: their provider Extras are bound
// to their parts as returned.
func labelled(r wire.Role) bool { return r == wire.RoleUser || r == wire.RoleTool }

// ref is the reference the note names: for a quoted image, the original
// it quotes, else the image itself.
func (r imageNote) ref() string {
	if isQuoted(r.img) {
		return r.img.QuotedRef.Format()
	}
	if r.img.Key == "" || r.node.ID == "" {
		return unaddressableImage
	}
	return resourceuri.FormatAttachment(r.node.ID, r.attach)
}

// head opens the note: "[image" or "[quoted image", the ordinal, the ref.
func (r imageNote) head() string {
	h := "[image"
	if isQuoted(r.img) {
		h = "[quoted image"
	}
	if r.ordinal > 0 {
		h += " " + strconv.Itoa(r.ordinal) + ":"
	}
	return h + " " + r.ref()
}

// text is the note. readHint, for a quoted image whose pixels are left
// out, adds how to Read it.
func (r imageNote) text(readHint bool) string {
	fields := []string{r.head()}
	n, img := r.node, r.img
	switch {
	case isQuoted(img):
		if img.Mime != "" {
			fields = append(fields, img.Mime)
		}
		if readHint {
			fields = append(fields, fmt.Sprintf("pixels not attached: if you need its details and this context has not shown it, Read(%q)", r.ref()))
		}
	case n.Role == wire.RoleAssistant:
		fields = append(fields, assistantImageFields(n, img)...)
	case n.Role == wire.RoleTool:
		if !img.SourceRef.IsZero() {
			fields = append(fields, "copy of "+img.SourceRef.Format())
		} else {
			fields = append(fields, "tool image")
			if img.Mime != "" {
				fields = append(fields, img.Mime)
			}
		}
	default:
		fields = append(fields, "user attachment")
		if img.Mime != "" {
			fields = append(fields, img.Mime)
		}
	}
	if r.sameAs != "" && r.sameAs != r.ref() && !isQuoted(img) && img.SourceRef.IsZero() {
		fields = append(fields, "same image as "+r.sameAs)
	}
	return strings.Join(fields, " | ") + "]"
}

// oversized is the note of a single historical image that exceeds
// MaxFitSourceBytes (32 MiB) when the model cannot take it as a link.
func (r imageNote) oversized(pullHint bool) string {
	if pullHint && r.img.Key != "" {
		return fmt.Sprintf("%s | omitted: exceeds 32 MiB inline size limit; use %s(source=%q, dest=...) to copy the original file]", r.head(), toolsdomain.ToolCopy, r.ref())
	}
	return r.head() + " | omitted: exceeds 32 MiB size limit and cannot be sent inline]"
}

// missing is the note of a historical image whose stored object is missing.
func (r imageNote) missing() string {
	return r.head() + " | omitted: image file is no longer available]"
}

// deleted is the note of a user-deleted attachment whose reference was revoked.
func deletedNote(name string) string {
	if name == "" {
		name = "image"
	}
	return fmt.Sprintf("[attachment deleted by user: %s]", name)
}

func fileAttachedNote(n wire.Node, attachIdx int, f wire.File, pullHint bool) string {
	name := f.Name
	if name == "" {
		name = "file"
	}
	mime := f.Mime
	if mime == "" {
		mime = "application/octet-stream"
	}
	meta := mime
	if f.Size > 0 {
		meta = fmt.Sprintf("%s, %s", humanSize(f.Size), mime)
	}
	ref := unaddressableImage
	if f.Key != "" && n.ID != "" {
		ref = resourceuri.FormatAttachment(n.ID, attachIdx)
	}
	if pullHint && ref != unaddressableImage {
		return fmt.Sprintf("[Attached file: %s (%s), ref: %s; use Read(%q) or Grep(path=%q) for text, or Copy(source=%q, dest=...) for binary or shell tools]", name, meta, ref, ref, ref, ref)
	}
	return fmt.Sprintf("[Attached file: %s (%s), ref: %s]", name, meta, ref)
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// quotedOversized is the note of a quoted image in Agent mode whose original
// exceeds MaxFitSourceBytes (32 MiB) and cannot be read with Read.
func (r imageNote) quotedOversized(pullHint bool) string {
	if pullHint && r.img.Key != "" {
		return fmt.Sprintf("%s | omitted: exceeds 32 MiB size limit and cannot be read with Read; use %s(source=%q, dest=...) to copy the original file]", r.head(), toolsdomain.ToolCopy, r.ref())
	}
	return r.head() + " | omitted: exceeds 32 MiB size limit and cannot be read]"
}

// assistantImageFields name what made an image of the model's reply: the
// image model and its prompt for a generated one, else the model and type.
func assistantImageFields(n wire.Node, img wire.Image) []string {
	var fields []string
	ig, ok := parseDisplayImageGen(n.Display)
	if !ok {
		if n.Origin.Model != "" {
			fields = append(fields, singleLine(n.Origin.Model, 64))
		}
		if img.Mime != "" {
			fields = append(fields, img.Mime)
		}
		return fields
	}
	if model := cmp.Or(ig.Model, ig.ModelName, n.Origin.Model); model != "" {
		fields = append(fields, singleLine(model, 64))
	}
	if prompt := cmp.Or(ig.Prompt, ig.RevisedPrompt); prompt != "" {
		fields = append(fields, fmt.Sprintf("prompt: %q", singleLine(prompt, 120)))
	}
	return fields
}

// imageOrdinals numbers the images of a user message holding several, in
// the order of its parts, from 1: out[i] for parts[i], 0 for a part that
// is not an image. Nil for any other message. The numbering is the
// message's own, so it reads the same while the turn is current and once
// it is history.
func imageOrdinals(n wire.Node) []int {
	if n.Role != wire.RoleUser {
		return nil
	}
	out := make([]int, len(n.Parts))
	k := 0
	for i, p := range n.Parts {
		if _, ok := p.(wire.Image); ok {
			k++
			out[i] = k
		}
	}
	if k < 2 {
		return nil
	}
	return out
}

func parseDisplayImageGen(raw json.RawMessage) (runevent.ImageGen, bool) {
	if len(raw) == 0 {
		return runevent.ImageGen{}, false
	}
	var env struct {
		ImageGen *runevent.ImageGen `json:"image_gen"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.ImageGen == nil {
		return runevent.ImageGen{}, false
	}
	return *env.ImageGen, true
}

func singleLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

// applyImageActions rewrites n's images by plans (absent: keep): one
// that stays keeps its pixels, behind its note when n is labelled; one
// that folds becomes its note. readHint is imageNote.text's.
func applyImageActions(n wire.Node, plans map[int]partPlan, readHint, pullHint bool) wire.Node {
	if n.Role == wire.RoleTool {
		return applyToolImageActions(n, plans, pullHint)
	}
	attach := wire.AttachmentIndices(n.Parts)
	ordinals := imageOrdinals(n)
	parts := make(wire.Parts, 0, len(n.Parts)+len(plans))
	for pIdx, p := range n.Parts {
		if f, isFile := p.(wire.File); isFile {
			plan, hasPlan := plans[pIdx]
			if !hasPlan || plan.action == imgKeep {
				parts = append(parts, f)
				continue
			}
			switch plan.action {
			case imgDegradeDeleted:
				name := f.Name
				if name == "" {
					name = "file"
				}
				parts = append(parts, wire.Text{Text: deletedNote(name)})
			case fileDegradeNote:
				parts = append(parts, wire.Text{Text: fileAttachedNote(n, attach[pIdx], f, pullHint)})
			case imgDropDisplayOnly:
			}
			continue
		}
		img, ok := p.(wire.Image)
		if !ok {
			parts = append(parts, p)
			continue
		}
		plan := plans[pIdx]
		note := imageNote{node: n, attach: attach[pIdx], img: img, sameAs: plan.sameAs}
		if ordinals != nil {
			note.ordinal = ordinals[pIdx]
		}
		switch plan.action {
		case imgKeep:
			if labelled(n.Role) {
				parts = append(parts, wire.Text{Text: note.text(false)})
			}
			parts = append(parts, img)
		case imgFoldRef:
			parts = append(parts, wire.Text{Text: note.text(readHint)})
		case imgDegradeOversized:
			parts = append(parts, wire.Text{Text: note.oversized(pullHint)})
		case imgDegradeMissing, imgQuotedMissing:
			parts = append(parts, wire.Text{Text: note.missing()})
		case imgDegradeDeleted:
			parts = append(parts, wire.Text{Text: deletedNote("image")})
		case imgQuotedOversized:
			parts = append(parts, wire.Text{Text: note.quotedOversized(pullHint)})
		case imgDropDisplayOnly:
			// Omitted; text content already carries canonical reference.
		}
	}
	out := n
	out.Parts = coalesceTextParts(n.Role, parts)
	return out
}

// applyToolImageActions puts the notes of a tool result's images in its
// text, unless the receipt already names the image; the images that stay
// keep their pixels.
func applyToolImageActions(n wire.Node, plans map[int]partPlan, pullHint bool) wire.Node {
	res, ok := n.Result()
	if !ok {
		return n
	}
	parts := wire.Parts{res}
	var notes []string
	attach := wire.AttachmentIndices(n.Parts)
	for pIdx := 1; pIdx < len(n.Parts); pIdx++ {
		p := n.Parts[pIdx]
		if f, isFile := p.(wire.File); isFile {
			// Tool file attachments (such as spilled large results) stay out of
			// upstream model context; res.Content already carries their
			// attachment:/<node_id>/<n> reference for on-demand Read/Grep/Copy.
			if plans[pIdx].action == imgDegradeDeleted {
				name := f.Name
				if name == "" {
					name = "file"
				}
				notes = append(notes, deletedNote(name))
			}
			continue
		}
		img, isImg := p.(wire.Image)
		if !isImg {
			parts = append(parts, p)
			continue
		}
		plan := plans[pIdx]
		note := imageNote{node: n, attach: attach[pIdx], img: img, sameAs: plan.sameAs}
		switch act := plan.action; act {
		case imgKeep, imgFoldRef:
			if !strings.Contains(res.Content, note.ref()) {
				notes = append(notes, note.text(false))
			}
			if act == imgKeep {
				parts = append(parts, img)
			}
		case imgDegradeOversized:
			notes = append(notes, note.oversized(pullHint))
		case imgDegradeMissing, imgQuotedMissing:
			notes = append(notes, note.missing())
		case imgDegradeDeleted:
			notes = append(notes, deletedNote("image"))
		case imgQuotedOversized:
			notes = append(notes, note.quotedOversized(pullHint))
		case imgDropDisplayOnly:
			// Plain-text receipt already carries attachment:/<node_id>/<n>.
		}
	}
	if len(notes) > 0 {
		if res.Content != "" {
			res.Content += "\n"
		}
		res.Content += strings.Join(notes, "\n")
		parts[0] = res
	}
	n.Parts = parts
	return n
}

// coalesceTextParts merges adjacent Text parts when no media parts remain on a
// user or assistant node, yielding a clean plain-text message body.
func coalesceTextParts(role wire.Role, parts wire.Parts) wire.Parts {
	if role != wire.RoleUser && role != wire.RoleAssistant {
		return parts
	}
	for _, p := range parts {
		if _, ok := p.(wire.Image); ok {
			return parts
		}
		if _, ok := p.(wire.File); ok {
			return parts
		}
	}
	out := make(wire.Parts, 0, len(parts))
	for _, p := range parts {
		t, ok := p.(wire.Text)
		if !ok {
			out = append(out, p)
			continue
		}
		if len(out) > 0 {
			if prev, prevText := out[len(out)-1].(wire.Text); prevText {
				if prev.Text != "" && t.Text != "" {
					prev.Text += "\n" + t.Text
				} else {
					prev.Text += t.Text
				}
				out[len(out)-1] = prev
				continue
			}
		}
		out = append(out, t)
	}
	return out
}
