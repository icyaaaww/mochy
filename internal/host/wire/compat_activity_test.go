package wire

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

const activityPath = "/api/v1/sessions/activity"

// oldRun is the old ActivityRun.
type oldRun struct {
	RunID   string `json:"run_id"`
	Session string `json:"session_id"`
	Status  string `json:"status"`
	Final   *int64 `json:"final_message_id"`
}

// oldEntry is the old BranchActivity, with Raw holding every key it sent.
type oldEntry struct {
	Session     string   `json:"session_id"`
	Tree        string   `json:"tree_id"`
	Title       string   `json:"title"`
	LastMessage string   `json:"last_message"`
	Pinned      bool     `json:"pinned"`
	UpdatedAt   string   `json:"updated_at"`
	Running     bool     `json:"running"`
	HasUnread   bool     `json:"has_unread"`
	Marked      bool     `json:"marked_unread"`
	ActiveRun   *oldRun  `json:"active_run"`
	LatestRun   *oldRun  `json:"latest_run"`
	UnreadRuns  []oldRun `json:"unread_runs"`
	PathEnd     int64    `json:"path_end"`
	Responders  []struct {
		Model string `json:"model"`
	} `json:"responders"`
}

type oldTree struct {
	Deleted  bool       `json:"deleted"`
	Version  int64      `json:"version"`
	Branches []oldEntry `json:"branches"`
}

type oldActivities struct {
	Activities map[string]oldTree `json:"activities"`
}

func (a oldActivities) entry(tree, session string) (oldEntry, bool) {
	for _, e := range a.Activities[tree].Branches {
		if e.Session == session {
			return e, true
		}
	}
	return oldEntry{}, false
}

// waitEntry waits for the snapshot to accept the session's entry.
func (p *compatProc) waitEntry(tree, session string, ok func(oldEntry) bool) (oldEntry, oldActivities) {
	p.t.Helper()
	var entry oldEntry
	var all oldActivities
	testkit.Eventually(p.t, "the entry for "+session, testkit.Patience, func() bool {
		all = oldActivities{}
		p.call(http.MethodGet, activityPath, nil, http.StatusOK, &all)
		e, found := all.entry(tree, session)
		entry = e
		return found && ok(e)
	})
	return entry, all
}

// putRead is PUT /sessions/{id}/read {read} and its answer.
func (p *compatProc) putRead(session string, read bool) oldActivities {
	p.t.Helper()
	var a oldActivities
	p.call(http.MethodPut, "/api/v1/sessions/"+session+"/read", map[string]any{"read": read}, http.StatusOK, &a)
	return a
}

// The old activity integration (internal/service/activity_integration_test.go,
// chat rows 41, 54) through the assembled stack: while the run streams the
// entry's active_run is the client runId on its branch; at the end
// latest_run is succeeded and unread; PUT read toggles has_unread and
// marked_unread and answers the tree; a client that drops the stream right
// after RUN_STARTED still sees the accepted run end unread; the entry's
// last result commits no later than the terminal version.
func TestCompatActivityIntegration(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		g := fakeoai.NewGate()
		earlyReplyGate := fakeoai.NewGate()
		defer earlyReplyGate.Release()
		secondReply := fakeoai.Text("second result")
		secondReply.Hold = earlyReplyGate
		up := fakeoai.New(t, gated(g, "persisted result"), secondReply)
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		s := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat("run-int", "", "question")))
		fs := s.until("RUN_STARTED")
		thread, _ := fs[len(fs)-1].ev["threadId"].(string)
		session, _ := fs[len(fs)-1].ev["sessionId"].(string)
		reached(t, g)
		e, _ := p.waitEntry(thread, session, func(e oldEntry) bool { return e.ActiveRun != nil })
		if !e.Running || e.ActiveRun.RunID != "run-int" || e.ActiveRun.Session != session || e.ActiveRun.Status != "running" {
			t.Fatalf("running entry = %+v active %+v", e, e.ActiveRun)
		}
		g.Release()
		if rest := s.rest(); rest[len(rest)-1].typ() != "RUN_FINISHED" {
			t.Fatalf("stream ended %v", types(rest))
		}
		e, a := p.waitEntry(thread, session, func(e oldEntry) bool { return !e.Running && e.LatestRun != nil })
		if e.LatestRun.Status != "succeeded" || e.LatestRun.RunID != "run-int" || !e.HasUnread ||
			e.LastMessage != "persisted result more" || len(e.UnreadRuns) != 1 || e.LatestRun.Final == nil {
			t.Fatalf("terminal entry = %+v latest %+v", e, e.LatestRun)
		}
		if a.Activities[thread].Version <= 0 {
			t.Fatalf("tree version = %d", a.Activities[thread].Version)
		}
		for _, read := range []bool{true, false} {
			got, ok := p.putRead(session, read).entry(thread, session)
			if !ok || got.HasUnread == read || got.Marked == read {
				t.Fatalf("read=%v answered %+v (found %v)", read, got, ok)
			}
		}

		// Disconnect after RUN_STARTED and mark the session read while the
		// accepted run is still in flight. Its later completion must be unread.
		b := p.chat("run-early", session, "again")
		early := p.open(p.request(http.MethodPost, "/api/v1/chat", b))
		early.until("RUN_STARTED")
		early.resp.Body.Close()
		reached(t, earlyReplyGate)
		readEntry, found := p.putRead(session, true).entry(thread, session)
		if !found || readEntry.HasUnread || readEntry.Marked || readEntry.ActiveRun == nil || readEntry.ActiveRun.RunID != "run-early" {
			t.Fatalf("mark read during detached run = %+v active %+v (found %v)", readEntry, readEntry.ActiveRun, found)
		}
		earlyReplyGate.Release()
		e, _ = p.waitEntry(thread, session, func(e oldEntry) bool {
			return !e.Running && e.LatestRun != nil && e.LatestRun.RunID == "run-early"
		})
		if e.LatestRun.Status != "succeeded" || !e.HasUnread || len(e.UnreadRuns) != 1 || e.UnreadRuns[0].RunID != "run-early" {
			t.Fatalf("after an early client failure = %+v latest %+v", e, e.LatestRun)
		}
	})
}

// activityFrame is one old activity event: its data, or a keepalive.
type activityFrame struct {
	keepalive bool
	raw       map[string]json.RawMessage
	update    oldActivities
}

func openActivity(t *testing.T, p *compatProc) <-chan activityFrame {
	t.Helper()
	s := p.open(p.request(http.MethodGet, activityPath+"/events", nil))
	out := make(chan activityFrame, 64)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(s.resp.Body)
		sc.Buffer(nil, 1<<20)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == ": keepalive":
				out <- activityFrame{keepalive: true}
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event == "activity":
				var f activityFrame
				data := []byte(strings.TrimPrefix(line, "data: "))
				if json.Unmarshal(data, &f.raw) != nil || json.Unmarshal(data, &f.update) != nil {
					t.Errorf("activity frame %s", data)
					return
				}
				out <- f
			}
		}
	}()
	return out
}

func nextUpdate(t *testing.T, frames <-chan activityFrame) activityFrame {
	t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatal("activity stream ended")
			}
			if !f.keepalive {
				return f
			}
		case <-timeout:
			t.Fatal("no activity frame")
		}
	}
}

// The old activity stream (code:conversation#36, #37) through the real
// stack: the first frame is the snapshot with snapshot:true; a pin gives a
// frame with only that tree and no snapshot key; keepalives come every 2s.
func TestCompatActivityStream(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("one"), fakeoai.Text("two"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		a := p.send(p.chat("run-a", "", "first"))
		b := p.send(p.chat("run-b", "", "second"))
		done := func(e oldEntry) bool { return !e.Running && e.LatestRun != nil }
		p.waitEntry(a.thread, a.session, done)
		p.waitEntry(b.thread, b.session, done)
		frames := openActivity(t, p)
		first := nextUpdate(t, frames)
		if string(first.raw["snapshot"]) != "true" || len(first.update.Activities) != 2 {
			t.Fatalf("first frame = %v", first.raw)
		}
		version := first.update.Activities[a.thread].Version
		p.call(http.MethodPatch, sessions+a.session, map[string]any{"pinned": true}, http.StatusNoContent, nil)
		f := nextUpdate(t, frames)
		tree, ok := f.update.Activities[a.thread]
		if _, has := f.raw["snapshot"]; has || len(f.update.Activities) != 1 || !ok ||
			len(tree.Branches) != 1 || !tree.Branches[0].Pinned || tree.Version <= version {
			t.Fatalf("pin frame = %v", f.raw)
		}
		// Cadence is checked with a synthetic clock by the stream unit tests.
		deadline := time.After(10 * time.Second)
		for n := 0; n < 2; {
			select {
			case f, ok := <-frames:
				if !ok {
					t.Fatal("activity stream ended")
				}
				if f.keepalive {
					n++
				}
			case <-deadline:
				t.Fatal("no two keepalives")
			}
		}
	})
}
