package execenv

import (
	"context"
	"io"
)

// Trees is an FS that moves a whole directory tree in one call: a bulk
// transfer between a world and the cloud space uses it instead of one call
// per file. A consumer type-asserts the FS; a world whose FS does not
// declare it, or whose provider returns ErrUnsupported, takes the calls one
// file at a time. Like Browser it is not part of the contract suite; each
// provider tests its own.
type Trees interface {
	// Archive streams t as a tar archive whose entry names are rooted at
	// t's base name: archiving /w/proj yields proj/a.txt. Symbolic and
	// hard links arrive as link entries, which the caller judges.
	Archive(ctx context.Context, t Target) (io.ReadCloser, error)
	// Extract creates the directory t and unpacks the regular files of
	// the tar stream r into it, entry names relative to t.
	Extract(ctx context.Context, t Target, r io.Reader) error
}

// BatchReader is an optional FS capability that reads a batch of small
// regular files in fewer round-trips than per-file Read. A consumer
// type-asserts FS; worlds without it read files individually.
//
// On success, ReadFiles returns a slice out with len(out) == len(ts) where
// out[i] holds the contents of ts[i] in the exact same order.
// Providers may cap a single response size; if an individual file exceeds
// that cap or changes while being read, ReadFiles returns ErrVersionConflict.
type BatchReader interface {
	ReadFiles(ctx context.Context, ts []Target) ([][]byte, error)
}
