package drive

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"time"

	"github.com/mochyai/difftest/scenario"
)

const activityEvents = "/v1/sessions/activity/events"

// follow opens the activity feed as one more device and waits for the
// snapshot a joining device gets first. Its frames are kept off the
// transcript: how a burst coalesces into frames is no behaviour.
func (x *executor) follow(i int, st scenario.Follow) error {
	base, err := x.sys.BaseURL(st.Proc)
	if err != nil {
		return err
	}
	s := openStream(http.MethodGet, base+activityEvents, nil, func(r *http.Request) { x.sys.Auth(st.Proc, r) })
	x.devices[st.Feed] = s
	got := s.await(timeoutOr(st.Timeout, time.Minute), func(frames []scenario.SSEFrame, ended bool) any {
		switch {
		case len(frames) > 0:
			return "joined"
		case ended:
			return "stream ended"
		}
		return nil
	})
	if got == nil {
		got = "timeout"
	}
	x.record(i, "follow "+st.Feed, got)
	return nil
}

// view is a device as of the frames it had when it was read.
type view struct {
	name   string
	dev    *stream
	frames int
	list   map[string]any
}

// views reads the named devices. A device's frames are read before the
// list they are compared with: the list is the store's state, which no
// frame has got ahead of.
func (x *executor) views(names []string) ([]view, error) {
	out := make([]view, 0, len(names))
	for _, name := range names {
		s, ok := x.devices[name]
		if !ok {
			return nil, fmt.Errorf("no followed feed %q", name)
		}
		frames := s.snapshot()
		out = append(out, view{name: name, dev: s, frames: len(frames), list: shown(frames)})
	}
	return out, nil
}

// behind are the devices that do not show the list body holds.
func behind(views []view, body any) []view {
	doc, _ := body.(map[string]any)
	list, _ := doc["activities"].(map[string]any)
	if list == nil {
		list = map[string]any{}
	}
	var out []view
	for _, v := range views {
		if !reflect.DeepEqual(v.list, list) {
			out = append(out, v)
		}
	}
	return out
}

// grew waits until the device has more than n frames; false when its
// stream ended first or the deadline passed.
func (v view) grew(deadline time.Time) bool {
	got := v.dev.await(time.Until(deadline), func(frames []scenario.SSEFrame, ended bool) any {
		switch {
		case len(frames) > v.frames:
			return true
		case ended:
			return false
		}
		return nil
	})
	grew, _ := got.(bool)
	return grew
}

// shown is the list a device shows after its frames, folded as a client
// folds them: a snapshot replaces the list, a delta replaces the trees it
// names unless it is not newer than what the device saw of that tree
// (tombstones included), and a tree with no entry left, or a tombstone, is
// not listed.
func shown(frames []scenario.SSEFrame) map[string]any {
	list := map[string]any{}
	seen := map[string]float64{}
	for _, f := range frames {
		ev, _ := f.Event.(map[string]any)
		if snap, _ := ev["snapshot"].(bool); snap {
			list, seen = map[string]any{}, map[string]float64{}
		}
		trees, _ := ev["activities"].(map[string]any)
		for tree, a := range trees {
			act, _ := a.(map[string]any)
			v := versionOf(act)
			if old, ok := seen[tree]; ok && v <= old {
				continue
			}
			seen[tree] = v
			if gone(act) {
				delete(list, tree)
			} else {
				list[tree] = act
			}
		}
	}
	return list
}

func versionOf(act map[string]any) float64 {
	n, _ := act["version"].(json.Number)
	v, _ := n.Float64()
	return v
}

func gone(act map[string]any) bool {
	if deleted, _ := act["deleted"].(bool); deleted {
		return true
	}
	branches, _ := act["branches"].([]any)
	return len(branches) == 0
}
