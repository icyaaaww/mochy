package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

// bodyCap is the size a request body may have (httpapi's maxBody): one
// that fits is served, one far past it is refused before anything is read
// into memory or written.
const bodyCap = 20 << 20

// padded is a send body whose message text makes it size bytes long.
func padded(key string, size int) string {
	const head, tail = `{"key":"`, `","message":{"content":"`
	const end = `"}}`
	fill := size - len(head) - len(key) - len(tail) - len(end)
	return head + key + tail + strings.Repeat("x", fill) + end
}

func TestRequestBodyCap(t *testing.T) {
	t.Parallel()
	servers(t, func(t *testing.T, s *server) {
		before := s.rows(t)
		if got := s.do(t, "POST", "/branches/b1/messages", "o1", padded("over", bodyCap+4096)); got.Code != http.StatusBadRequest {
			t.Fatalf("a body past the cap: %d %v, want 400", got.Code, got.Body)
		}
		bomb := strings.Repeat("[", bodyCap/2)
		if got := s.do(t, "POST", "/branches/b1/messages", "o1", bomb); got.Code != http.StatusBadRequest {
			t.Fatalf("a nesting bomb: %d %v, want 400", got.Code, got.Body)
		}
		if after := s.rows(t); after != before {
			t.Fatalf("refused bodies changed rows: %+v -> %+v", before, after)
		}
		if got := s.do(t, "POST", "/branches/b1/messages", "o1", padded("fits", bodyCap)); got.Code != http.StatusAccepted {
			t.Fatalf("a body of exactly the cap: %d %v, want 202", got.Code, got.Body)
		}
	})
}
