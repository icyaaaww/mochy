package blob

import (
	"crypto/sha256"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Key limits. Every provider accepts exactly the keys ValidKey accepts.
const (
	MaxKeyLen     = 512
	MaxSegmentLen = 80
)

// Signing limits shared by every provider.
const (
	MaxGetTTL  = 7 * 24 * time.Hour
	MaxPutTTL  = 15 * time.Minute
	MaxPutSize = 5 << 30
)

// ValidKey is the one key rule for every provider: valid UTF-8 split into
// non-empty segments by "/", no leading or trailing "/", no "." or ".."
// segment, each segment at most MaxSegmentLen bytes and the whole key at
// most MaxKeyLen bytes. It returns nil or an error wrapping ErrInvalidKey.
func ValidKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w: empty", ErrInvalidKey)
	}
	if len(key) > MaxKeyLen {
		return fmt.Errorf("%w: %d bytes exceeds %d", ErrInvalidKey, len(key), MaxKeyLen)
	}
	if !utf8.ValidString(key) {
		return fmt.Errorf("%w: not valid UTF-8", ErrInvalidKey)
	}
	for seg := range strings.SplitSeq(key, "/") {
		switch {
		case seg == "":
			return fmt.Errorf("%w: empty segment in %q", ErrInvalidKey, key)
		case seg == "." || seg == "..":
			return fmt.Errorf("%w: dot segment in %q", ErrInvalidKey, key)
		case len(seg) > MaxSegmentLen:
			return fmt.Errorf("%w: segment of %d bytes exceeds %d", ErrInvalidKey, len(seg), MaxSegmentLen)
		}
	}
	return nil
}

var inlineSafe = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
	"text/plain": true,
}

// InlineSafe reports whether a signed GET may display contentType inline.
// It is the only allowlist: every other type is forced to download.
func InlineSafe(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && inlineSafe[mt]
}

// Download is the Content-Type and Content-Disposition a signed GET serves
// for an object of contentType, named filename when it is not empty. Types
// outside InlineSafe download as application/octet-stream attachments, so
// user content never renders under the serving origin. When attachment is
// true, Content-Disposition is forced to attachment even for InlineSafe types.
func Download(contentType, filename string, attachment bool) (ct, disposition string) {
	disposition, ct = "inline", contentType
	if !InlineSafe(contentType) {
		disposition, ct = "attachment", "application/octet-stream"
	} else if attachment {
		disposition = "attachment"
	}
	if filename != "" {
		if v := mime.FormatMediaType(disposition, map[string]string{"filename": filename}); v != "" {
			disposition = v
		}
	}
	return ct, disposition
}

// Span resolves opts against an object of the given size into the offset and
// byte count to read. It returns ErrInvalidRange when the span leaves the
// object; an offset equal to size selects zero bytes.
func Span(size int64, opts GetOpts) (offset, n int64, err error) {
	if opts.Offset < 0 || opts.Offset > size {
		return 0, 0, fmt.Errorf("%w: offset %d of %d", ErrInvalidRange, opts.Offset, size)
	}
	rest := size - opts.Offset
	if opts.Length < 0 {
		return opts.Offset, rest, nil
	}
	if opts.Length > rest {
		return 0, 0, fmt.Errorf("%w: %d bytes at %d of %d", ErrInvalidRange, opts.Length, opts.Offset, size)
	}
	return opts.Offset, opts.Length, nil
}

// CheckSignOpts applies the signing limits every provider shares: the method
// is GET or PUT, the TTL is positive and within the method's maximum, and a
// declared PUT carries a content type and a size in [0, MaxPutSize].
func CheckSignOpts(opts SignOpts) error {
	maxTTL := MaxGetTTL
	switch opts.Method {
	case http.MethodGet:
	case http.MethodPut:
		maxTTL = MaxPutTTL
		if opts.Size < 0 || opts.Size > MaxPutSize {
			return fmt.Errorf("blob: signed PUT size %d outside [0, %d]", opts.Size, int64(MaxPutSize))
		}
		if opts.ContentType == "" && !opts.Unmeasured {
			return fmt.Errorf("blob: signed PUT needs a content type")
		}
	default:
		return fmt.Errorf("blob: cannot sign method %q", opts.Method)
	}
	if opts.TTL <= 0 || opts.TTL > maxTTL {
		return fmt.Errorf("blob: signed %s TTL %v outside (0, %v]", opts.Method, opts.TTL, maxTTL)
	}
	return nil
}

// StagingKey names the temporary object for a legacy upload. Consumers copy
// validated bytes to their immutable key before use and reclaim this key
// after the signed URL expires.
func StagingKey(key string) string { return fmt.Sprintf("uploads/%x", sha256.Sum256([]byte(key))) }

// IsStagingKey identifies the reserved upload namespace.
func IsStagingKey(key string) bool { return strings.HasPrefix(key, "uploads/") }
