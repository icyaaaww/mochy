// Package sse is the account activity stream: GET /activity/stream. The
// first frame is the snapshot, then trees frames carrying each changed
// tree whole (a gone one deleted), plus pref-changed frames. Events carry
// no id: a reconnect starts again from the snapshot. A comment keepalive goes out every Keepalive and never reads the
// store. Feed health (live, syncing, offline) is the client's to derive
// from the connection (D-act-6).
package sse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// Keepalive matches execution/sse.Keepalive: some client network paths
// hold the tail of a response until more bytes follow, and the client
// declares a stream lost after 6s of silence (code:conversation#36).
const Keepalive = 2 * time.Second

// WriteTimeout bounds each frame, so a stalled client ends its stream.
const WriteTimeout = 10 * time.Second

// Event names.
const (
	EventSnapshot = "snapshot"
	EventTrees    = "trees"
	EventPref     = "pref-changed"
)

// Watcher is what the route calls; *app.FollowFeed satisfies it.
type Watcher interface {
	Watch(ctx context.Context, p kernel.Principal) <-chan app.Frame
}

// PrefJSON is a pref-changed frame; topic "*" asks the client to re-read
// every preference.
type PrefJSON struct {
	Topic string `json:"topic"`
}

// Register adds the stream route to mux. A nil w, a deployment without a
// Hint subscription, answers 503.
func Register(mux *http.ServeMux, w Watcher) {
	mux.HandleFunc("GET /activity/stream", func(rw http.ResponseWriter, r *http.Request) {
		if w == nil {
			http.Error(rw, "activity stream unavailable", http.StatusServiceUnavailable)
			return
		}
		p, ok := identity.PrincipalFrom(r.Context())
		if !ok {
			http.Error(rw, "unauthenticated", http.StatusUnauthorized)
			return
		}
		h := rw.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		rw.WriteHeader(http.StatusOK)
		s := stream{w: rw, rc: http.NewResponseController(rw)}
		if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return
		}
		_ = s.run(r.Context(), w.Watch(r.Context(), p)) // the client left, a write failed or the feed closed; the headers are sent, so there is no one to tell, and the client reconnects
	})
}

type stream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

var errClosed = errors.New("sse: feed closed the stream")

// run writes every frame of ch and a keepalive every Keepalive until ctx
// ends, a write fails or the feed closes ch (the client reconnects).
func (s stream) run(ctx context.Context, ch <-chan app.Frame) error {
	t := time.NewTicker(Keepalive)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if err := s.write([]byte(": keepalive\n\n")); err != nil {
				return err
			}
		case f, ok := <-ch:
			if !ok {
				return errClosed
			}
			if err := s.frame(f); err != nil {
				return err
			}
		}
	}
}

func (s stream) frame(f app.Frame) error {
	switch {
	case f.Snapshot != nil:
		return s.event(EventSnapshot, app.SnapshotView(*f.Snapshot))
	case f.Trees != nil:
		return s.event(EventTrees, app.TreesView(f.Trees))
	case f.PrefChanged != nil:
		return s.event(EventPref, PrefJSON{Topic: f.PrefChanged.Topic})
	}
	return nil
}

// event writes one SSE event.
func (s stream) event(name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", name, data)
	return s.write(b.Bytes())
}

// write sends one frame under WriteTimeout and flushes it.
func (s stream) write(b []byte) error {
	if err := s.rc.SetWriteDeadline(time.Now().Add(WriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := s.w.Write(b); err != nil {
		return err
	}
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}
