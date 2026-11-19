package localfs

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/mochyai/mochy/internal/blob"
)

// Each object file starts with a fixed header that becomes visible with the
// content in the same link:
//
//	magic [8] | sha256 [32] | content-type length [2] | content type, zero padded
//
// The object's size is the file length minus headerLen.
const (
	headerLen      = 512
	magic          = "mochyb1\n"
	ctOffset       = len(magic) + 32 + 2
	maxContentType = headerLen - ctOffset
)

func encodeHeader(o blob.PutOpts) ([]byte, error) {
	if len(o.ContentType) > maxContentType {
		return nil, fmt.Errorf("localfs: content type of %d bytes exceeds %d", len(o.ContentType), maxContentType)
	}
	h := make([]byte, headerLen)
	copy(h, magic)
	copy(h[len(magic):], o.SHA256[:])
	binary.BigEndian.PutUint16(h[len(magic)+32:], uint16(len(o.ContentType)))
	copy(h[ctOffset:], o.ContentType)
	return h, nil
}

// readHeader reads the header of an object file of fileSize bytes into the
// object's Info.
func readHeader(r io.ReaderAt, key string, fileSize int64) (blob.Info, error) {
	h := make([]byte, headerLen)
	if _, err := r.ReadAt(h, 0); err != nil {
		return blob.Info{}, fmt.Errorf("localfs: read header of %q: %w", key, err)
	}
	n := int(binary.BigEndian.Uint16(h[len(magic)+32:]))
	if string(h[:len(magic)]) != magic || n > maxContentType {
		return blob.Info{}, fmt.Errorf("localfs: object %q has a corrupt header", key)
	}
	info := blob.Info{Key: key, Size: fileSize - headerLen, ContentType: string(h[ctOffset : ctOffset+n])}
	copy(info.SHA256[:], h[len(magic):])
	return info, nil
}
