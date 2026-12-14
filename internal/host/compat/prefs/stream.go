package prefs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/kernel"
)

// keepalive is the old stream's (preferences_handler.go:18); each frame's
// write is bounded by httpkit.WriteTimeout, the old sse.go:13 bound.
const keepalive = 15 * time.Second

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
	s := httpkit.StartSSE(ctx, w, d.clk)
	if s.Event("preferences", last) != nil {
		return
	}
	stop := s.Keepalive(keepalive)
	defer stop()
	d.follow(s.Context(), s, p, hints, last)
}

func (d *deps) follow(ctx context.Context, s *httpkit.SSE, p kernel.Principal, hints <-chan struct{}, last []byte) {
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
			if s.Event("preferences", raw) != nil {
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
