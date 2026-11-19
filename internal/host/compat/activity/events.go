package activity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/kernel"
)

// Keepalive is the old activityKeepalive, the same as activity/sse's: a
// client declares the stream lost after 6s of silence
// (code:conversation#36). It reads nothing.
const Keepalive = 2 * time.Second

const writeTimeout = 10 * time.Second

// update is one old activity event: the trees it replaces, and snapshot
// on a frame that replaces the whole list.
type update struct {
	Activities map[kernel.TreeID]TreeActivity `json:"activities"`
	Snapshot   bool                           `json:"snapshot,omitempty"`
}

// events is the old stream: the snapshot first (snapshot:true), then one
// frame per change holding each changed tree whole, and a keepalive every
// Keepalive. The feed's trees frames are whole trees already. Without a
// feed it is 503.
func (d *deps) events(w http.ResponseWriter, r *http.Request) {
	if d.feed == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	frames := d.feed.Watch(ctx, p)
	s := startSSE(w)
	tick := time.NewTicker(Keepalive)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s.frame(": keepalive\n\n") != nil {
				return
			}
		case f, open := <-frames:
			if !open {
				return
			}
			u, send := apply(f, d.names(ctx, p.Owner))
			if send && s.send(u) != nil {
				return
			}
		}
	}
}

// apply turns frame f into the event it makes; send is false for a frame
// that changes no tree (a preference hint). A tree whose last entry left
// the list goes empty, a gone one deleted.
func apply(f actapp.Frame, n names) (update, bool) {
	switch {
	case f.Snapshot != nil:
		u := update{Activities: map[kernel.TreeID]TreeActivity{}, Snapshot: true}
		for _, t := range f.Snapshot.Trees {
			if len(t.Items) > 0 {
				u.Activities[t.Tree] = n.treeView(t)
			}
		}
		return u, true
	case len(f.Trees) > 0:
		u := update{Activities: map[kernel.TreeID]TreeActivity{}}
		for _, t := range f.Trees {
			u.Activities[t.Tree] = n.treeView(t)
		}
		return u, true
	}
	return update{}, false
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
	w.WriteHeader(http.StatusOK)
	s := &sse{w: w, rc: http.NewResponseController(w)}
	_ = s.rc.Flush()
	return s
}

func (s *sse) send(u update) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return s.frame(fmt.Sprintf("event: activity\ndata: %s\n\n", data))
}

func (s *sse) frame(f string) error {
	_ = s.rc.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := io.WriteString(s.w, f); err != nil {
		return err
	}
	return s.rc.Flush()
}
