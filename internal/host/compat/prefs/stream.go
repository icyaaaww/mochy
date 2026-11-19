package prefs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// keepalive and writeTimeout are the old stream's (preferences_handler.go:18,
// sse.go:13).
const (
	keepalive    = 15 * time.Second
	writeTimeout = 10 * time.Second
)

const keepaliveFrame = ": keepalive\n\n"

var errNoStream = errors.New("stream unavailable")

// stream answers 503 without a hint transport, as the old one without
// pubsub. It sends the snapshot on connect, then the re-read value after each
// owner's hint when it differs from the last frame, and a keepalive that
// reads nothing. It ends with the request or with the watch.
func (d *deps) stream(w http.ResponseWriter, r *http.Request) {
	if d.watch == nil {
		http.Error(w, errNoStream.Error(), http.StatusServiceUnavailable)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Watch before the snapshot so a change during the read is not missed.
	hints := d.watch(ctx, p.Owner)
	last, err := d.snapshot(ctx, p)
	if err != nil {
		d.log.Error("compat: preferences snapshot failed", "owner", p.Owner, "err", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	s := startSSE(w)
	if s.send(last) != nil {
		return
	}
	d.follow(ctx, s, p, hints, last)
}

func (d *deps) follow(ctx context.Context, s *sse, p kernel.Principal, hints <-chan struct{}, last []byte) {
	tick := time.NewTicker(keepalive)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case _, open := <-hints:
			if !open {
				return
			}
			raw, err := d.snapshot(ctx, p)
			if err != nil {
				d.log.Warn("compat: preferences re-read failed", "owner", p.Owner, "err", err)
				return
			}
			if bytes.Equal(raw, last) {
				continue
			}
			last = raw
			if s.send(raw) != nil {
				return
			}
		case <-tick.C:
			if s.frame(keepaliveFrame) != nil {
				return
			}
		}
	}
}

func (d *deps) snapshot(ctx context.Context, p kernel.Principal) ([]byte, error) {
	prefs, err := d.read(ctx, p)
	if err != nil {
		return nil, err
	}
	return json.Marshal(prefs)
}

type sse struct {
	w  io.Writer
	rc *http.ResponseController
}

func startSSE(w http.ResponseWriter) *sse {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	return &sse{w: w, rc: http.NewResponseController(w)}
}

func (s *sse) send(data []byte) error {
	return s.frame(fmt.Sprintf("event: preferences\ndata: %s\n\n", data))
}

func (s *sse) frame(f string) error {
	_ = s.rc.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := io.WriteString(s.w, f); err != nil {
		return err
	}
	return s.rc.Flush()
}
