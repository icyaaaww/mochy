//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// activityTree is one tree of an activity stream frame.
type activityTree struct {
	Deleted  bool  `json:"deleted"`
	Version  int64 `json:"version"`
	Branches []struct {
		Session string `json:"session_id"`
		Running bool   `json:"running"`
		Origin  *struct {
			Kind            string `json:"kind"`
			ParentSessionID string `json:"parent_session_id"`
			ToolCallID      string `json:"spawned_by_tool_call_id"`
		} `json:"origin"`
		LatestRun *struct {
			Status string `json:"status"`
		} `json:"latest_run"`
	} `json:"branches"`
}

// activityUpdate is one frame of GET /api/v1/sessions/activity/events;
// Snapshot marks the whole list.
type activityUpdate struct {
	Activities map[string]activityTree `json:"activities"`
	Snapshot   bool                    `json:"snapshot"`
}

// childTreeOf is the tree holding a sub-agent of parent, "" when none does.
func (u activityUpdate) childTreeOf(parent string) string {
	for tree, t := range u.Activities {
		for _, b := range t.Branches {
			if b.Origin != nil && b.Origin.Kind == "agent" && b.Origin.ParentSessionID == parent {
				return tree
			}
		}
	}
	return ""
}

// activityStream is one open activity feed.
type activityStream struct {
	cancel context.CancelFunc
	frames chan activityUpdate
	err    error // read after frames closes
}

func (s *activityStream) close() { s.cancel() }

// activityEvents opens the owner's activity feed. The server sends the
// whole list first, then one frame per changed tree.
func (c *client) activityEvents() *activityStream {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req := c.request(http.MethodGet, "/api/v1/sessions/activity/events", nil).WithContext(ctx)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		cancel()
		c.t.Fatalf("activity events: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		c.t.Fatalf("activity events = %d", resp.StatusCode)
	}
	s := &activityStream{cancel: cancel, frames: make(chan activityUpdate, 64)}
	c.t.Cleanup(s.close)
	go func() {
		defer resp.Body.Close()
		defer close(s.frames)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		var data []string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if len(data) == 0 {
					continue
				}
				var u activityUpdate
				if s.err = json.Unmarshal([]byte(strings.Join(data, "\n")), &u); s.err != nil {
					return
				}
				select {
				case s.frames <- u:
				case <-ctx.Done():
					return
				}
				data = nil
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			}
		}
		s.err = sc.Err()
	}()
	return s
}

// until waits for a frame stop accepts.
func (s *activityStream) until(t *testing.T, what string, timeout time.Duration, stop func(activityUpdate) bool) activityUpdate {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case u, ok := <-s.frames:
			if !ok {
				t.Fatalf("activity stream closed before %s: %v", what, s.err)
			}
			if stop(u) {
				return u
			}
		case <-deadline:
			t.Fatalf("no activity frame for %s within %v", what, timeout)
		}
	}
}

// ended is a delta frame in which tree ended, Running and succeeded.
func ended(u activityUpdate, tree string) bool {
	if u.Snapshot {
		return false
	}
	t, ok := u.Activities[tree]
	if !ok {
		return false
	}
	for _, b := range t.Branches {
		if !b.Running && b.LatestRun != nil && b.LatestRun.Status == "succeeded" {
			return true
		}
	}
	return false
}

// configureAgentFor sets up a delegation's own preset on up, so the child
// can be answered by another upstream than its parent's. Unlike configure
// it is an agent even without tool groups.
func (c *client) configureAgentFor(up *fakeoai.Server, id string, groups ...string) string {
	c.t.Helper()
	if groups == nil {
		groups = []string{}
	}
	return c.configureAt(up, id, groups...)
}

// A background sub-agent that finishes moves its tree in the activity
// stream within the coalescing time, with nothing polling the list: the
// feed is woken by the run's commit and reads only that tree.
func TestActivityFeedPushesBackgroundTaskEnd(t *testing.T) {
	dsn, dir := pgEngine.dsn(t), t.TempDir()
	hold := fakeoai.NewGate()
	child := fakeoai.New(t, held(hold, "child report"))
	parent := fakeoai.New(t)
	s := startServer(t, "A", dsn, filepath.Join(dir, "a"))
	childPreset := s.configureAgentFor(child, "e2e-child")
	preset := s.configure(parent, "agent")
	parent.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_1", Name: "Agent",
		Arguments: `{"description":"Slow task","prompt":"take your time","run_in_background":true,"agent_id":"` + childPreset + `"}`}}},
		fakeoai.Text("receipt seen"))
	adm := s.newTree(preset, "delegate")

	// The parent gets the receipt and goes on while the child's call is held.
	testkit.Eventually(t, "the parent's turn after the receipt", testkit.Patience, func() bool {
		return len(parent.ChatRequests()) >= 2
	})
	reached(t, hold)
	feed := s.activityEvents()
	snap := feed.until(t, "the list", testkit.Patience, func(u activityUpdate) bool { return u.Snapshot })
	tree := snap.childTreeOf(adm.Branch)
	if tree == "" {
		t.Fatalf("the sub-agent's tree is not in the list: %+v", snap)
	}

	released := time.Now()
	hold.Release()
	feed.until(t, "the sub-agent's end", 3*time.Second, func(u activityUpdate) bool { return ended(u, tree) })
	if took := time.Since(released); took > 2*time.Second {
		t.Fatalf("the end reached the feed %v after it committed: that is a poll, not a push", took)
	}
}
