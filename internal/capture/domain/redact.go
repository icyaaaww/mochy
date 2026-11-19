package domain

import "net/http"

// safeHeaders are the response headers a recording keeps: an allowlist, so
// a header nobody thought of is never stored.
var safeHeaders = []string{"Content-Type", "Content-Encoding", "Retry-After", "X-Request-Id"}

// SafeHeaders is h with only the safe headers.
func SafeHeaders(h http.Header) http.Header {
	out := http.Header{}
	for _, name := range safeHeaders {
		if v := h.Values(name); len(v) > 0 {
			out[name] = v
		}
	}
	return out
}
