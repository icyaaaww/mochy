package resourceuri

import (
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
)

// FindAttachments is every attachment reference written in text, each once,
// in the order it first appears. A reference starts at "attachment:" in any
// case that does not continue a longer scheme name or a path, and runs over
// the bytes a node ID or a '/' can be; Parse decides whether that run is
// one. Any other byte ends it, so a reference inside a Markdown image or
// link, in quotes or brackets, or ending a sentence is found as written,
// while one that runs on into more of a path ("attachment:/n/0/x") is not.
func FindAttachments(text string) []AttachmentRef {
	var (
		out  []AttachmentRef
		seen map[AttachmentRef]bool
	)
	scanAttachments(text, func(_, _ int, ref AttachmentRef) {
		if seen[ref] {
			return
		}
		if seen == nil {
			seen = map[AttachmentRef]bool{}
		}
		seen[ref] = true
		out = append(out, ref)
	})
	return out
}

// RekeyAttachments changes just the node ID of each recognized reference
// with a replacement, preserving the spelling of the scheme and all prose.
// A nonempty only restricts replacements to that source node.
func RekeyAttachments(text string, ids map[AttachmentRef]kernel.NodeID, only kernel.NodeID) string {
	var b strings.Builder
	last := 0
	scanAttachments(text, func(start, end int, ref AttachmentRef) {
		if only != "" && only != ref.Node {
			return
		}
		if id := ids[ref]; id != "" {
			b.WriteString(text[last:start])
			b.WriteString(string(id))
			last = end
		}
	})
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// visit receives the byte range of the node ID for every occurrence.
func scanAttachments(text string, visit func(start, end int, ref AttachmentRef)) {
	prefix := SchemeAttachment + ":"
	for i := 0; ; {
		j := strings.Index(text[i:], ":/")
		if j < 0 {
			return
		}
		colon := i + j
		i = colon + 1
		start := colon + 1 - len(prefix)
		if start < 0 || !strings.EqualFold(text[start:colon+1], prefix) || start > 0 && (schemeByte(text[start-1]) || text[start-1] == '/') {
			continue
		}
		end := colon + 1
		for end < len(text) && refByte(text[end]) {
			end++
		}
		p, err := Parse(text[start:end])
		if err == nil && p.Kind == KindAttachment {
			node := colon + 2
			visit(node, node+len(p.Attachment.Node), p.Attachment)
		}
	}
}

// schemeByte reports a byte that can be part of a scheme name.
func schemeByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'
}

// refByte reports a byte an attachment reference can hold after its scheme:
// a node ID's ('-', '_', letters and digits), or '/'.
func refByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c == '/'
}
