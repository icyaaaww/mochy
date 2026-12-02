package wire

import (
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
)

// ImageOriginKey is resourceuri.OriginKey of img, attachment attachIdx of
// node: lookupOrigin finds the blob key of the original a scaled copy
// names (OriginLookup); nil finds none.
func ImageOriginKey(node kernel.NodeID, attachIdx int, img Image,
	lookupOrigin func(resourceuri.AttachmentRef) (string, bool)) string {
	var sourceKey string
	if !img.SourceRef.IsZero() && lookupOrigin != nil {
		if key, ok := lookupOrigin(img.SourceRef); ok {
			sourceKey = key
		}
	}
	return resourceuri.OriginKey(resourceuri.AttachmentRef{Node: node, Index: attachIdx}, img.Key, img.SourceRef, sourceKey)
}

// OriginLookup finds the blob key of the image a reference names among
// entries, for ImageOriginKey. It indexes node entries on first use.
func OriginLookup(entries []PathEntry) func(resourceuri.AttachmentRef) (string, bool) {
	var byID map[kernel.NodeID]Parts
	return func(ref resourceuri.AttachmentRef) (string, bool) {
		if byID == nil {
			byID = make(map[kernel.NodeID]Parts, len(entries))
			for _, e := range entries {
				if n, ok := e.Entry.(Node); ok {
					byID[n.ID] = n.Parts
				}
			}
		}
		parts, ok := byID[ref.Node]
		if !ok {
			return "", false
		}
		img, ok := ImagePartAt(parts, ref.Index)
		return img.Key, ok && img.Key != ""
	}
}
