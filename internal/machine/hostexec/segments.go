//go:build darwin || linux || windows

package hostexec

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/execenv"
)

// A record's output is a run of segments named by the offset of their
// first byte: out holds the one at 0, out.N the one at N. Without Keep, out
// is the only one, as in every record of an older shim.
func segPath(rec string, start int64) string {
	if start == 0 {
		return filepath.Join(rec, "out")
	}
	return filepath.Join(rec, "out."+strconv.FormatInt(start, 10))
}

// segments lists the starts of rec's segments in order; none when rec is
// gone.
func segments(rec string) ([]int64, error) {
	ents, err := os.ReadDir(rec)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var starts []int64
	for _, e := range ents {
		if e.Name() == "out" {
			starts = append(starts, 0)
		} else if s, ok := strings.CutPrefix(e.Name(), "out."); ok {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
				starts = append(starts, n)
			}
		}
	}
	slices.Sort(starts)
	return starts, nil
}

// outState lists rec's segments and returns their starts and the offset
// just past the last output byte. A segment deleted between the listing
// and its stat is listed again; a record gone reads as no output.
func outState(rec string) (starts []int64, size int64, err error) {
	for {
		if starts, err = segments(rec); err != nil || len(starts) == 0 {
			return nil, 0, err
		}
		last := starts[len(starts)-1]
		fi, err := os.Stat(segPath(rec, last))
		if err == nil {
			return starts, last + fi.Size(), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, 0, err
		}
	}
}

// outSize is the offset just past rec's last output byte.
func outSize(rec string) (int64, error) {
	_, size, err := outState(rec)
	return size, err
}

// readOut reads at most n bytes of rec's output below size from off,
// stopping at the end of a segment; starts is a listing of rec's segments.
// When the bytes at off were rotated away the data starts at the oldest
// kept byte instead: from is where it starts.
func readOut(rec string, starts []int64, off, n, size int64) (data []byte, from int64, err error) {
	for len(starts) > 0 {
		from = max(off, starts[0])
		i, found := slices.BinarySearch(starts, from)
		if !found {
			i--
		}
		end := size
		if i+1 < len(starts) {
			end = min(end, starts[i+1])
		}
		if end <= from {
			return nil, from, nil
		}
		data, err = readAt(segPath(rec, starts[i]), from-starts[i], min(n, end-from))
		// A segment deleted since the listing: the oldest kept one moved on.
		if !errors.Is(err, fs.ErrNotExist) {
			return data, from, err
		}
		if starts, err = segments(rec); err != nil {
			return nil, off, err
		}
	}
	return nil, off, nil
}

// segWriter writes a record's output: to out alone without keep, else in
// segments of execenv.SegmentSize(keep), deleting the whole segments older
// than the newest keep bytes each time a segment fills and the next starts.
type segWriter struct {
	rec       string
	keep, seg int64
	f         *os.File
	start, n  int64 // the current segment's start and length
	low       int64 // the oldest segment not deleted
}

func newSegWriter(rec string, keep int64, out *os.File) *segWriter {
	return &segWriter{rec: rec, keep: keep, seg: execenv.SegmentSize(keep), f: out}
}

func (w *segWriter) Write(p []byte) (int, error) {
	if w.keep == 0 {
		return w.f.Write(p)
	}
	done := 0
	for len(p) > 0 {
		m, err := w.f.Write(p[:min(int64(len(p)), w.seg-w.n)])
		done, w.n, p = done+m, w.n+int64(m), p[m:]
		if err != nil {
			return done, err
		}
		if w.n == w.seg {
			if err := w.roll(); err != nil {
				return done, err
			}
		}
	}
	return done, nil
}

// roll starts the next segment and deletes the old ones. A segment that
// cannot be deleted stays, and so do the newer ones, until the next roll
// tries again: it costs disk, not output. The shim has nowhere to report
// it; its own output channel is the command's.
func (w *segWriter) roll() error {
	f, err := createOut(segPath(w.rec, w.start+w.seg))
	if err != nil {
		return err
	}
	if err := w.f.Close(); err != nil {
		f.Close()
		return err
	}
	w.f, w.start, w.n = f, w.start+w.seg, 0
	for ; w.low+w.seg <= w.start-w.keep; w.low += w.seg {
		if prune(segPath(w.rec, w.low)) != nil {
			break
		}
	}
	return nil
}

// prune deletes a segment, first renaming it out of the names segments
// lists: on Windows a file deleted while a reader holds it keeps its name
// until closed, and opening it fails with access denied, not as missing.
func prune(path string) error {
	gone := path + ".rm"
	if err := os.Rename(path, gone); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(gone); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (w *segWriter) Close() error { return w.f.Close() }
