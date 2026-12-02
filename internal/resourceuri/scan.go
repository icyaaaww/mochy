package resourceuri

import "strings"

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
	prefix := SchemeAttachment + ":"
	for i := 0; ; {
		j := strings.Index(text[i:], ":/")
		if j < 0 {
			return out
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
		if err != nil || p.Kind != KindAttachment || seen[p.Attachment] {
			continue
		}
		if seen == nil {
			seen = map[AttachmentRef]bool{}
		}
		seen[p.Attachment] = true
		out = append(out, p.Attachment)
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
