package execenv

import (
	"context"
	"fmt"
)

// ReadFile reads the whole file at t through as many Reads as the provider
// needs, returning at most max+1 bytes so a caller can tell a file over max
// from one at max. Every Read must report the same Version; a change between
// them returns ErrVersionConflict.
func ReadFile(ctx context.Context, fsys FS, t Target, max int64) ([]byte, Version, error) {
	var out []byte
	var v Version
	for off := int64(0); off <= max; {
		b, bv, err := fsys.Read(ctx, t, off, max+1-off)
		if err != nil {
			return nil, "", err
		}
		if off > 0 && bv != v {
			return nil, "", fmt.Errorf("%w: %s changed while it was read", ErrVersionConflict, t.DisplayPath)
		}
		v = bv
		if len(b) == 0 {
			break
		}
		out = append(out, b...)
		off += int64(len(b))
	}
	return out, v, nil
}
