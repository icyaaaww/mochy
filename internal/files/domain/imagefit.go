package domain

import (
	"errors"
	"fmt"
)

// Image fitting and inlining limits shared across files, tools, model and run.
//
// Division of responsibility:
//   - MaxFitSourceBytes (32 MiB): max raw image bytes read into memory for
//     fitting (model inline delivery, Read attachment, reference image precheck).
//   - MaxInlineFitBytes (3.5 MiB): target and passthrough byte budget when
//     inlining an image for ordinary vision/chat models (base64 ~4.89 MB < 5 MB).
//   - MaxInlineBytes (10 MiB): retained for non-image file reads (Keys.Read),
//     history inline budget (HistoryBytesBounded), and default pure-image
//     reference cap when a model declares no MaxInputImageBytes.
//   - MaxDecodePixels (64M): max pixel count decoded into memory to block
//     decompression bombs.
//   - MaxInlineSide (2000): max width or height for conversational model image
//     delivery (inline and fitted model URLs alike).
//   - InlineTargetArea (2000*2000): target pixel area when downscaling an
//     image for conversational model delivery.
const (
	MaxFitSourceBytes = 32 << 20
	MaxInlineFitBytes = 7 << 19
	MaxInlineBytes    = 10 << 20
	MaxDecodePixels   = 64_000_000
	MaxInlineSide     = 2000
	InlineTargetArea  = MaxInlineSide * MaxInlineSide
)

// ImageTooLargeError wraps ErrTooLarge with the observed size and enforced limit.
type ImageTooLargeError struct {
	Size  int64
	Limit int64
}

func (e *ImageTooLargeError) Error() string {
	if e.Size > 0 {
		return fmt.Sprintf("%s: %d > %d", ErrTooLarge, e.Size, e.Limit)
	}
	return fmt.Sprintf("%s: more than %d bytes", ErrTooLarge, e.Limit)
}

func (e *ImageTooLargeError) Unwrap() error { return ErrTooLarge }

// ImagePixelsError wraps ErrImagePixelsTooLarge with the decoded dimensions and
// whichever limit was exceeded: MaxDim for single-side caps or Limit for total
// pixel count caps.
type ImagePixelsError struct {
	Width  int
	Height int
	MaxDim int
	Limit  int64
}

func (e *ImagePixelsError) Error() string {
	if e.MaxDim > 0 {
		return fmt.Sprintf("%s: %dx%d exceeds %dx%d", ErrImagePixelsTooLarge, e.Width, e.Height, e.MaxDim, e.MaxDim)
	}
	return fmt.Sprintf("%s: %dx%d exceeds %d pixels", ErrImagePixelsTooLarge, e.Width, e.Height, e.Limit)
}

func (e *ImagePixelsError) Unwrap() error { return ErrImagePixelsTooLarge }

// IsFitLimitError reports whether err is a deterministic inline-image fitting
// limit failure (source byte cap, decode pixel/side cap, or incompressible).
// Transient I/O, cancellation, decode corruption, and authorization errors
// return false.
func IsFitLimitError(err error) bool {
	return errors.Is(err, ErrTooLarge) ||
		errors.Is(err, ErrImagePixelsTooLarge) ||
		errors.Is(err, ErrImageIncompressible)
}
