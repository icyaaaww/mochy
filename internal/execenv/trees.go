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
	// Walk lists every regular file below the directory t, with its size
	// and, when the world can hash, its SHA-256. A missing t is an empty
	// listing; a listing the provider cannot give whole is an error, never
	// a partial one.
	Walk(ctx context.Context, t Target) ([]TreeFile, error)
}

// TreeFile is one file Walk found. Rel is slash-separated and relative to
// the walked directory; SHA256 is nil when the world did not hash it.
type TreeFile struct {
	Rel    string
	Size   int64
	SHA256 []byte
}
