package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
)

// sse writes the old stream's frames on the shared writer, which bounds
// each frame by httpkit.WriteTimeout and keeps the run's frames and the
// keepalive (httpkit.Keepalive, the old chat.go cadence) whole and in order.
type sse struct{ *httpkit.SSE }

func newSSE(ctx context.Context, w http.ResponseWriter) *sse {
	return &sse{httpkit.StartSSE(ctx, w, wallclock.Clock{})}
}

// event writes ev as one frame, with "id: N" unless id is noID. Every
// event carries the old timestamp, unix ms at the write, as the old
// encoder's events did (it built each one as it wrote it).
func (s *sse) event(id int64, ev any) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if len(data) < 2 || data[0] != '{' {
		return fmt.Errorf("stream: event %T is not a JSON object", ev)
	}
	var b bytes.Buffer
	if id != noID {
		b.WriteString("id: " + strconv.FormatInt(id, 10) + "\n")
	}
	b.WriteString(`data: {"timestamp":` + strconv.FormatInt(time.Now().UnixMilli(), 10))
	if len(data) > 2 {
		b.WriteByte(',')
	}
	b.Write(data[1:])
	b.WriteString("\n\n")
	return s.Frame(b.Bytes())
}

// WriteOnly answers with a 200 event stream holding only ev: the old
// pre-stream failures (RUN_ACTIVE, nothing_to_continue, ...).
func WriteOnly(w http.ResponseWriter, r *http.Request, ev any) {
	_ = newSSE(r.Context(), w).event(noID, ev) // the 200 is sent: a client gone or an event that does not encode has no one to tell
}
