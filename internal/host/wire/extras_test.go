package wire

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	msgwire "github.com/mochyai/mochy/internal/msg/wire"
)

// A key dropped on write is logged with its key and origin, once per
// (origin, key): the same key again is not logged, another key or another
// origin is.
func TestWriteDropIsLoggedOnce(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	r := msgwire.NewRegistry()
	r.OnWriteDrop(logWriteDrop(slog.New(slog.NewTextHandler(&buf, nil))))
	r.DropWritten("ch-1/m", "x_signature")
	r.DropWritten("ch-1/m", "x_signature")
	r.DropWritten("ch-1/m", "y_details")
	r.DropWritten("ch-2/m", "x_signature")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "key=x_signature") || !strings.Contains(lines[0], "origin=ch-1/m") ||
		!strings.Contains(lines[1], "key=y_details") || !strings.Contains(lines[2], "origin=ch-2/m") {
		t.Fatalf("log = %q", buf.String())
	}
	if r.Dropped() != 4 {
		t.Fatalf("dropped = %d, want every drop counted", r.Dropped())
	}
}
