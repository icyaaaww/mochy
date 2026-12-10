//go:build darwin || linux || windows

package hostexec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

// putFiles unpacks a single-layer fs.put payload (<FSPutHead JSON>\n<raw>)
// into the world. Every segment carries a target path resolved via e.target,
// matching fs.write path and in-place write semantics.
func (e *Executor) putFiles(ctx context.Context, payload []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	headBytes, raw, ok := bytes.Cut(payload, []byte{'\n'})
	if !ok {
		return fmt.Errorf("hostexec: payload: missing header newline")
	}
	var head FSPutHead
	if err := json.Unmarshal(headBytes, &head); err != nil {
		return fmt.Errorf("hostexec: payload: %w", err)
	}
	_, fullRoot, err := e.target(head.World, head.Root)
	if err != nil {
		return err
	}
	rawLen := int64(len(raw))
	var total int64
	for _, seg := range head.Segs {
		if seg.Path == "" || seg.Off < 0 || seg.Len < 0 || seg.Off > math.MaxInt64-seg.Len {
			return refuse(CodeInvalid, "put segment path=%q off=%d len=%d", seg.Path, seg.Off, seg.Len)
		}
		if seg.Len > rawLen-total {
			return refuse(CodeInvalid, "put segment lengths exceed payload (%d bytes)", rawLen)
		}
		total += seg.Len
	}
	if total != rawLen {
		return refuse(CodeInvalid, "put segment length sum %d does not match payload %d", total, rawLen)
	}

	e.fmu.Lock()
	defer e.fmu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(fullRoot, 0o755); err != nil {
		return err
	}
	var pos int64
	for _, seg := range head.Segs {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, dst, err := e.target(head.World, seg.Path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		f, _, err := openRegularFile(dst, seg.Path, os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			return err
		}
		chunk := raw[pos : pos+seg.Len]
		if seg.Off == 0 {
			if _, err := writeRegular(f, chunk); err != nil {
				return err
			}
		} else {
			if err := writeSegmentAt(f, chunk, seg.Off); err != nil {
				return err
			}
		}
		pos += seg.Len
	}
	return nil
}

func writeSegmentAt(f *os.File, data []byte, off int64) error {
	if len(data) > 0 {
		if _, err := f.WriteAt(data, off); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}
