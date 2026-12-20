// Package domain holds the files rules: the Object and SpaceEntry
// aggregates, the protected-prefix grant table, and the PlaceEntry,
// RemoveEntry and PlanUpload services. It is pure: time comes in as a
// parameter and nothing does I/O.
package domain

import "errors"

var (
	// ErrInvalidPath: the path cannot be normalized or breaks a length or
	// character rule.
	ErrInvalidPath = errors.New("files: invalid path")
	// ErrInvalidDeclaration: a declared size is negative, the hash is
	// missing, the media type is empty, or a required target is missing.
	ErrInvalidDeclaration = errors.New("files: invalid declaration")
	// ErrNotFound: the object or entry does not exist, belongs to another
	// owner, or is not readable by the caller. All three look the same so
	// existence never leaks.
	ErrNotFound = errors.New("files: not found")
	// ErrProtectedPrefix: no write access to a protected prefix.
	ErrProtectedPrefix = errors.New("files: protected prefix")
	// ErrTooLarge: the declared or observed size exceeds MaxSize.
	ErrTooLarge = errors.New("files: too large")
	// ErrObjectNotReady: the referenced object is not committed, or its
	// blob has not been written yet.
	ErrObjectNotReady = errors.New("files: object not ready")
	// ErrObjectExpired: the pending object passed its ExpiresAt.
	ErrObjectExpired = errors.New("files: object expired")
	// ErrContentMismatch: the observation differs from the declaration, or
	// a commit came without an observation.
	ErrContentMismatch = errors.New("files: content mismatch")
	// ErrObjectMisbound: owner, Use or target do not match, or the object
	// is already bound.
	ErrObjectMisbound = errors.New("files: object misbound")
	// ErrVersionConflict: the EntryToken or the object row version moved.
	ErrVersionConflict = errors.New("files: version conflict")
	// ErrMediaUnsupported: a chat image is not png, jpeg, webp or gif.
	ErrMediaUnsupported = errors.New("files: media type not supported")
	// ErrImageDecode: image bytes cannot be parsed or decoded as a supported image.
	ErrImageDecode = errors.New("files: cannot decode image")
	// ErrImagePixelsTooLarge: image dimensions exceed MaxDecodePixels.
	ErrImagePixelsTooLarge = errors.New("files: image dimensions exceed decode limit")
	// ErrImageIncompressible: image cannot be compressed within the byte budget.
	ErrImageIncompressible = errors.New("files: image cannot be compressed within limit")
	// ErrGrantOverlap: two grant prefixes overlap.
	ErrGrantOverlap = errors.New("files: grant prefixes overlap")
	// ErrObjectDeleted: the file or attachment reference was deleted/revoked by
	// the user and is permanently gone.
	ErrObjectDeleted = errors.New("files: object deleted")
	// ErrDeleteConfirmationRequired: deleting a file or folder with active
	// references requires explicit confirmation with the current impact token.
	ErrDeleteConfirmationRequired = errors.New("files: delete confirmation required")
)

// DeleteConflictError reports that a delete cannot proceed without explicit
// confirmation (or that the confirmed impact token drifted before commit).
type DeleteConflictError struct {
	Impact  DeleteImpact
	Drifted bool
}

func (e *DeleteConflictError) Error() string {
	if e.Drifted {
		return "files: delete impact changed; refresh confirmation"
	}
	return "files: delete confirmation required"
}

func (e *DeleteConflictError) Unwrap() error { return ErrDeleteConfirmationRequired }
