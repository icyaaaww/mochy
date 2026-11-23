package kit

import filesdomain "github.com/mochyai/mochy/internal/files/domain"

// ByteRange aliases files/domain.ByteRange for compatibility callers.
type ByteRange = filesdomain.ByteRange

// ErrRange aliases files/domain.ErrRange.
var ErrRange = filesdomain.ErrRange

// ParseRange delegates to files/domain.ParseRange.
func ParseRange(value string, size int64) (ByteRange, error) {
	return filesdomain.ParseRange(value, size)
}
