package wire

import (
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
)

// A node's binary attachments are its Image and File parts; the n of
// attachment:/<node_id>/<n> counts them in order from 0 (resourceuri), so in
// a node [File, Image] the image is attachment 1. These are the only
// numbering of a node's attachments: nothing counts images alone.

// attachmentKind is what p is to attachment numbering.
func attachmentKind(p Part) resourceuri.PartKind {
	switch p.(type) {
	case Image:
		return resourceuri.PartImage
	case File:
		return resourceuri.PartFile
	}
	return resourceuri.PartNonBinary
}

// AttachmentIndices is, for each of parts, its attachment index, or -1 for
// a part that is not an attachment.
func AttachmentIndices(parts Parts) []int {
	return resourceuri.AttachmentIndices(parts, attachmentKind)
}

// AttachmentAt is the attachment idx of parts: an Image or a File.
func AttachmentAt(parts Parts, idx int) (Part, bool) {
	pos, ok := resourceuri.PartIndexAt(parts, attachmentKind, idx)
	if !ok {
		return nil, false
	}
	return parts[pos], true
}

// ImagePartAt is the attachment idx of parts when that attachment is an
// image.
func ImagePartAt(parts Parts, idx int) (Image, bool) {
	p, ok := AttachmentAt(parts, idx)
	if !ok {
		return Image{}, false
	}
	img, ok := p.(Image)
	return img, ok
}

// pendingNode stands for a tool result node's ID in the receipt the tool
// writes before the loop mints that ID. It holds ':', which no kernel ID
// does, so it never names a real node.
const pendingNode kernel.NodeID = "pending:node"

// PendingAttachmentRef is the reference a tool writes in its text receipt
// for its result's attachment idx before the result node has an ID.
func PendingAttachmentRef(idx int) string {
	return resourceuri.FormatAttachment(pendingNode, idx)
}

// ResolvePendingAttachmentRefs binds every PendingAttachmentRef in text to
// node, the ID the loop minted for the result. The loop calls it only on the
// receipts of the tools that write pending references, so other output that
// happens to hold the same text is never rewritten; with no node yet, text
// stays as it is.
func ResolvePendingAttachmentRefs(text string, node kernel.NodeID) string {
	pending := strings.TrimSuffix(PendingAttachmentRef(0), "0")
	if node == "" || !strings.Contains(text, pending) {
		return text
	}
	return strings.ReplaceAll(text, pending, strings.TrimSuffix(resourceuri.FormatAttachment(node, 0), "0"))
}
