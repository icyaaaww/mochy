package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Keepalive is the interval of the comment frames written after
// RUN_STARTED; WriteTimeout bounds each frame (old chat.go:1159, sse.go:13).
const (
	Keepalive    = 2 * time.Second
	WriteTimeout = 10 * time.Second
)

// errWrite wraps a failed frame write: the client is gone, nothing is lost.
var errWrite = errors.New("stream: write failed")

// sse writes frames for the run and for the keepalive loop, in order.
type sse struct {
	mu sync.Mutex
	w  io.Writer
	rc *http.ResponseController
}

func newSSE(w http.ResponseWriter) *sse {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	return &sse{w: w, rc: http.NewResponseController(w)}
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
	return s.frame(b.Bytes())
}

func (s *sse) frame(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.rc.SetWriteDeadline(time.Now().Add(WriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("%w: %w", errWrite, err)
	}
	if _, err := s.w.Write(b); err != nil {
		return fmt.Errorf("%w: %w", errWrite, err)
	}
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("%w: %w", errWrite, err)
	}
	return nil
}

// keepalive writes a comment frame every Keepalive until the returned stop,
// which waits for the loop to end.
func (s *sse) keepalive(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(Keepalive)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if s.frame([]byte(": keepalive\n\n")) != nil {
					return
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

// WriteOnly answers with a 200 event stream holding only ev: the old
// pre-stream failures (RUN_ACTIVE, nothing_to_continue, ...).
func WriteOnly(w http.ResponseWriter, ev any) {
	_ = newSSE(w).event(noID, ev)
}
