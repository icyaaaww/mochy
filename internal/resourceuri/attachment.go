package resourceuri

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
)

// AttachmentRef is the Index-th binary attachment part of node Node, from
// 0. It is what history stores for a reference ({"node", "idx"}); the
// attachment:/ form is written only on the way out (Format). The zero
// value is no reference.
type AttachmentRef struct {
	Node  kernel.NodeID `json:"node"`
	Index int           `json:"idx"`
}

// IsZero reports the zero value, no reference.
func (a AttachmentRef) IsZero() bool { return a == AttachmentRef{} }

// Valid reports whether a names an attachment Parse can read back: a kernel
// node ID and an index that fits a signed 32-bit int.
func (a AttachmentRef) Valid() bool {
	_, err := kernel.ParseID[kernel.NodeID](string(a.Node))
	return err == nil && a.Index >= 0 && a.Index <= math.MaxInt32
}

// Format writes a as attachment:/<node_id>/<n>, or "" when a has no node or
// a negative index. Parse reads the result back to a exactly when a.Valid().
func (a AttachmentRef) Format() string {
	if a.Node == "" || a.Index < 0 {
		return ""
	}
	return SchemeAttachment + ":/" + string(a.Node) + "/" + strconv.Itoa(a.Index)
}

// FormatAttachment writes the idx-th attachment of node (AttachmentRef.Format).
func FormatAttachment(node kernel.NodeID, idx int) string {
	return AttachmentRef{Node: node, Index: idx}.Format()
}

// OriginKey is the key that merges every occurrence of one picture, for
// the occurrence that is attachment self, stored under blob key (none for
// an inline-only image). A scaled copy names its original source, whose
// blob key sourceKey is when the caller found it: the copy then merges
// with that original. Otherwise the occurrence is its blob key, which a
// quoted image shares with what it quotes. The result is "key:<blob key>";
// a copy whose original was not found is "ref:<the original's reference>",
// and an inline-only image, which has neither, "inline:<node>/<n>", never
// a reference. The prefixes keep a key from passing for either.
func OriginKey(self AttachmentRef, key string, source AttachmentRef, sourceKey string) string {
	switch {
	case !source.IsZero() && sourceKey != "":
		return "key:" + sourceKey
	case !source.IsZero():
		return "ref:" + source.Format()
	case key != "":
		return "key:" + key
	}
	return "inline:" + string(self.Node) + "/" + strconv.Itoa(self.Index)
}

// PartKind is what a part of a node is to attachment numbering.
type PartKind uint8

const (
	PartNonBinary PartKind = iota // text, reasoning, a tool call or result
	PartImage
	PartFile
)

// AttachmentIndices numbers the binary attachments of a node's parts, the
// <n> of attachment:/<node_id>/<n>: out[i] is the index of parts[i] among
// the parts kind says are binary, counted in order from 0 whatever their
// kind, and -1 for a part that is not binary.
func AttachmentIndices[T any](parts []T, kind func(T) PartKind) []int {
	out := make([]int, len(parts))
	n := 0
	for i, p := range parts {
		if kind(p) == PartNonBinary {
			out[i] = -1
			continue
		}
		out[i] = n
		n++
	}
	return out
}

// PartIndexAt is the position in parts of the idx-th binary attachment
// (AttachmentIndices); ok is false when there is none.
func PartIndexAt[T any](parts []T, kind func(T) PartKind, idx int) (pos int, ok bool) {
	if idx < 0 {
		return 0, false
	}
	n := 0
	for i, p := range parts {
		if kind(p) == PartNonBinary {
			continue
		}
		if n == idx {
			return i, true
		}
		n++
	}
	return 0, false
}

// parseAttachment reads "/<node_id>/<n>": a kernel ID and a decimal index
// without leading zeros that fits a signed 32-bit int.
func parseAttachment(raw, rest string) (Parsed, error) {
	body, ok := strings.CutPrefix(rest, "/")
	if !ok {
		return Parsed{}, malformed(raw, SchemeAttachment, rest)
	}
	node, n, ok := strings.Cut(body, "/")
	if !ok {
		return Parsed{}, fmt.Errorf("%w %q: want attachment:/<node_id>/<n>", ErrMalformedURI, raw)
	}
	id, err := kernel.ParseID[kernel.NodeID](node)
	if err != nil {
		return Parsed{}, fmt.Errorf("%w %q: %v", ErrMalformedURI, raw, err)
	}
	idx, err := strconv.ParseUint(n, 10, 31)
	if err != nil || n != "0" && n[0] == '0' {
		return Parsed{}, fmt.Errorf("%w %q: index %q", ErrMalformedURI, raw, n)
	}
	return Parsed{Kind: KindAttachment, Attachment: AttachmentRef{Node: id, Index: int(idx)}}, nil
}
