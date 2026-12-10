package execenv

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
)

const (
	// maxPutBytes caps the raw file data carried by one fs.put RPC.
	maxPutBytes int64 = 4 << 20
	// putHeadBudget bounds the JSON header line of one fs.put RPC so many
	// small file descriptors never push the frame over the message limit.
	putHeadBudget int64 = 64 << 10
	// putWait bounds how long one fs.put call may run on the daemon.
	putWait = 2 * time.Minute
)

// treeFS adds execenv.Trees to fsys when the daemon speaks protocol >= 1.2.
type treeFS struct{ fsys }

var _ execenv.Trees = treeFS{}

// Archive is unsupported on machine worlds; callers fall back to per-file reads.
func (treeFS) Archive(context.Context, execenv.Target) (io.ReadCloser, error) {
	return nil, execenv.ErrUnsupported
}

// Extract unpacks regular files from tar stream r into directory t using
// batched stateless fs.put RPCs bounded by the provider's putBytes and
// putHeadBudget. Non-regular tar entries are skipped; non-local entry names
// are rejected with an error.
func (f treeFS) Extract(ctx context.Context, t execenv.Target, r io.Reader) error {
	putBytes := f.w.p.putBytes
	baseHead, err := json.Marshal(fsPutHead{World: f.w.h.world(), Root: t.Path})
	if err != nil {
		return err
	}
	// Reserve the ,"segs":[] wrapper bytes added when Segs is non-empty.
	baseBytes := int64(len(baseHead)) + int64(len(`,"segs":[]`))

	tr := tar.NewReader(r)
	var (
		segs      []fsPutSeg
		raw       []byte
		headBytes = baseBytes
		largeBuf  []byte
		sent      bool
	)
	flush := func() error {
		if err := f.sendPut(ctx, t.Path, segs, raw); err != nil {
			return err
		}
		segs = segs[:0]
		raw = raw[:0]
		headBytes = baseBytes
		sent = true
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		rel := path.Clean(hdr.Name)
		if rel == "." || rel == ".." || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "../") {
			return fmt.Errorf("machine: unsafe tar entry %q", hdr.Name)
		}
		segPath := joinChildPath(t.Path, rel)

		if hdr.Size > putBytes {
			if len(segs) > 0 {
				if err := flush(); err != nil {
					return err
				}
			}
			if largeBuf == nil {
				largeBuf = make([]byte, putBytes)
			}
			for off := int64(0); off < hdr.Size; {
				if err := ctx.Err(); err != nil {
					return err
				}
				want := min(putBytes, hdr.Size-off)
				if _, err := io.ReadFull(tr, largeBuf[:want]); err != nil {
					return err
				}
				if err := f.sendPut(ctx, t.Path, []fsPutSeg{{Path: segPath, Off: off, Len: want}}, largeBuf[:want]); err != nil {
					return err
				}
				sent = true
				off += want
			}
			continue
		}

		seg := fsPutSeg{Path: segPath, Len: hdr.Size}
		segJSON, err := json.Marshal(seg)
		if err != nil {
			return err
		}
		segBytes := int64(len(segJSON)) + 1
		if len(segs) > 0 && (int64(len(raw))+hdr.Size > putBytes || headBytes+segBytes > putHeadBudget) {
			if err := flush(); err != nil {
				return err
			}
		}
		if hdr.Size > 0 {
			start := len(raw)
			raw = slices.Grow(raw, int(hdr.Size))[:start+int(hdr.Size)]
			if _, err := io.ReadFull(tr, raw[start:]); err != nil {
				return err
			}
		}
		segs = append(segs, seg)
		headBytes += segBytes
	}

	if len(segs) > 0 || !sent {
		return flush()
	}
	return nil
}

func (f treeFS) sendPut(ctx context.Context, root string, segs []fsPutSeg, raw []byte) error {
	head, err := json.Marshal(fsPutHead{World: f.w.h.world(), Root: root, Segs: segs})
	if err != nil {
		return err
	}
	payload := make([]byte, len(head)+1+len(raw))
	copy(payload, head)
	payload[len(head)] = '\n'
	copy(payload[len(head)+1:], raw)
	return f.w.p.callJSON(ctx, f.w.h, opFSPut, payload, nil, putWait)
}

func joinChildPath(root, rel string) string {
	return strings.TrimRight(root, "/") + "/" + rel
}
