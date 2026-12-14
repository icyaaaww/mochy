package activity

import (
	"encoding/json"
	"net/http"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/kernel"
)

// update is one old activity event: the trees it replaces, and snapshot
// on a frame that replaces the whole list.
type update struct {
	Activities map[kernel.TreeID]TreeActivity `json:"activities"`
	Snapshot   bool                           `json:"snapshot,omitempty"`
}

// events is the old stream: the snapshot first (snapshot:true), then one
// frame per change holding each changed tree whole, and a keepalive every
// httpkit.Keepalive (the old activityKeepalive) that reads nothing. The
// feed's trees frames are whole trees already. Without a feed it is 503.
func (d *deps) events(w http.ResponseWriter, r *http.Request) {
	if d.feed == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	p, ok := principal(w, r)
	if !ok {
		return
	}
	s := httpkit.StartSSE(r.Context(), w, d.clk)
	ctx := s.Context()
	frames := d.feed.Watch(ctx, p)
	stop := s.Keepalive(httpkit.Keepalive)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case f, open := <-frames:
			if !open {
				return
			}
			u, send := apply(f, d.names(ctx, p.Owner))
			if send && d.send(s, u) != nil {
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

// send writes u as the old activity event.
func (d *deps) send(s *httpkit.SSE, u update) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return s.Event("activity", data)
}
