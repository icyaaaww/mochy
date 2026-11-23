package domain

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// ByteRange is the part of a file one response serves: Length bytes from
// Offset, answered with Status (200 whole, 206 partial).
type ByteRange struct {
	Offset, Length int64
	Status         int
}

// ErrRange: a Range header asks for several ranges, or one outside the file.
var ErrRange = errors.New("invalid range")

// ParseRange reads one Range header against size: bytes=a-b, a- or
// -n; several ranges, or one outside the file, are refused. No header is
// the whole file.
func ParseRange(value string, size int64) (ByteRange, error) {
	if value == "" {
		return ByteRange{Length: size, Status: http.StatusOK}, nil
	}
	spec, ok := strings.CutPrefix(value, "bytes=")
	if size < 0 || !ok || strings.Contains(spec, ",") {
		return ByteRange{}, ErrRange
	}
	a, b, ok := strings.Cut(spec, "-")
	if !ok || strings.Contains(b, "-") || a == "" && b == "" {
		return ByteRange{}, ErrRange
	}
	if a == "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 || size == 0 {
			return ByteRange{}, ErrRange
		}
		n = min(n, size)
		return ByteRange{Offset: size - n, Length: n, Status: http.StatusPartialContent}, nil
	}
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 || start >= size {
		return ByteRange{}, ErrRange
	}
	end := size - 1
	if b != "" {
		if end, err = strconv.ParseInt(b, 10, 64); err != nil || end < start {
			return ByteRange{}, ErrRange
		}
		end = min(end, size-1)
	}
	return ByteRange{Offset: start, Length: end - start + 1, Status: http.StatusPartialContent}, nil
}
