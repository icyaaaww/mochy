package app_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/tool"
)

func sessionReads(d fx) runapp.SessionReads {
	return runapp.SessionReads{DB: d.DB, Exec: d.Exec, Inbox: d.Stores.Inbox, Activity: actapp.NewGetSessions(activitydata.New(d.DB).SessionEntries), Conversation: d.Stores.Conversation}
}

func peerPark(t *testing.T, r *rig, w loop.Write, targets ...kernel.BranchID) {
	calls := make([]kernel.NodeID, len(targets))
	for i := range calls {
		calls[i] = kernel.NodeID(fmt.Sprintf("call-%d", i))
	}
	park := delegationPark(t, w.Ref.Run, calls...)
	for i, to := range targets {
		call := &park.Outcome.Delegations[i]
		call.Kind = tool.DeferSessionMessage
		var err error
		call.Intent, err = json.Marshal(runapp.MessageIntent{To: to, Message: "peer message", Call: string(calls[i])})
		if err != nil {
			t.Fatal(err)
		}
	}
	r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
	res := r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease})
	if res.Kind != runapp.ResultWait {
		t.Fatalf("send: %+v", res)
	}
	for _, call := range park.Outcome.Delegations {
		st, err := r.Exec.ReadResult(ctx, call.Exec)
		if err != nil || !strings.Contains(string(st.Result.Inline), `"success":true`) {
			t.Fatalf("receipt %s %v", st.Result.Inline, err)
		}
	}
}

func TestPeerSendAndSessionReads(t *testing.T) {
	rigs(t, func(t *testing.T, r *rig) {
		a, b := answered(t, r.fx, "send-a"), answered(t, r.fx, "send-b")
		peerPark(t, r, a, b.Branch)
		peerPark(t, r, a, b.Branch)
		if r.pendingTurns(t, b.Branch) != 1 {
			t.Fatal("replayed send did not leave exactly one item")
		}
		reads := sessionReads(r.fx)
		limit := 1
		list, err := reads.List(ctx, owner, runapp.ListSessionOptions{Mode: "history", Limit: &limit})
		if err != nil {
			t.Fatal(err)
		}
		list2, err := reads.List(ctx, owner, runapp.ListSessionOptions{Mode: "history", Limit: &limit, Cursor: list["nextCursor"].(string)})
		if err != nil {
			t.Fatal(err)
		}
		if list["sessions"].([]runapp.SessionSummary)[0].ID == list2["sessions"].([]runapp.SessionSummary)[0].ID {
			t.Fatal("cursor repeated the session")
		}
		if _, err := reads.List(ctx, p2.Owner, runapp.ListSessionOptions{Mode: "history", Cursor: list["nextCursor"].(string)}); err == nil {
			t.Fatal("foreign cursor accepted")
		}
		if _, err := reads.Read(ctx, p2.Owner, runapp.ReadSessionOptions{Session: b.Branch}); err == nil {
			t.Fatal("foreign session visible")
		}
		if _, err := reads.List(ctx, owner, runapp.ListSessionOptions{}); err != nil {
			t.Fatal(err)
		}
		page, err := reads.Read(ctx, owner, runapp.ReadSessionOptions{Session: b.Branch})
		if err != nil {
			t.Fatal(err)
		}
		s := page["session"].(runapp.SessionSummary)
		if s.ID != b.Branch || s.Pending != 1 || s.Status != "running" {
			t.Fatalf("summary %+v", s)
		}
		if r.pendingTurns(t, b.Branch) != 1 {
			t.Fatal("read consumed the message")
		}
	})
}

func TestCrossingSessionMessagesPG(t *testing.T) {
	var redo storetest.Redos
	rs := pgProcesses(t, 2, &redo)
	a, b := answered(t, rs[0].fx, "a"), answered(t, rs[1].fx, "b")
	shared := answered(t, rs[0].fx, "shared")
	start := make(chan struct{})
	done := make(chan struct{}, 2)
	for _, pair := range []struct {
		r       *rig
		w       loop.Write
		targets []kernel.BranchID
	}{{rs[0], a, []kernel.BranchID{shared.Branch, b.Branch}}, {rs[1], b, []kernel.BranchID{a.Branch, shared.Branch}}} {
		go func() { defer func() { done <- struct{}{} }(); <-start; peerPark(t, pair.r, pair.w, pair.targets...) }()
	}
	close(start)
	<-done
	<-done
	if redo.Counts().Deadlock != 0 {
		t.Fatalf("crossing sends deadlocked: %+v", redo.Counts())
	}
	if rs[0].pendingTurns(t, shared.Branch) != 2 || rs[0].pendingTurns(t, a.Branch) != 1 || rs[0].pendingTurns(t, b.Branch) != 1 {
		t.Fatal("missing cross-session delivery")
	}
}

func TestPeerWakesAndRepliesToSource(t *testing.T) {
	rigs(t, func(t *testing.T, r *rig) {
		a := answered(t, r.fx, "peer-source")
		target, lease := r.admitOn(t, "peer-target")
		b := runWrite(t, r.fx, target.Run, lease)
		open(t, r.fx, b)
		if err := r.Stores.EndRun(ctx, endPlan(t, r.fx, b.Ref.Run, b.Ref.Lease, domain.Completed())); err != nil {
			t.Fatal(err)
		}
		peerPark(t, r, a, b.Branch)
		if err := r.wakes().WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: b.Branch}, "peer-wake"); err != nil {
			t.Fatal(err)
		}
		run, err := r.Runs.Last(ctx, b.Branch)
		if err != nil || run == nil || run.Lineage.Parent != nil || run.Kind != domain.KindWake {
			t.Fatalf("wake: %+v %v", run, err)
		}
		reads := sessionReads(r.fx)
		page, err := reads.Read(ctx, owner, runapp.ReadSessionOptions{Session: b.Branch})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(page["turns"])
		if err != nil || !strings.Contains(string(raw), `"from_session_id":"`+string(a.Branch)+`"`) || !strings.Contains(string(raw), `"from_run_id":"`+string(a.Ref.Run)+`"`) {
			t.Fatalf("missing source: %s %v", raw, err)
		}
		cursor := page["page"].(map[string]any)["nextCursor"].(*string)
		if cursor == nil {
			t.Fatal("missing cursor")
		}
		older, err := reads.Read(ctx, owner, runapp.ReadSessionOptions{Session: b.Branch, Cursor: *cursor})
		if err != nil {
			t.Fatal(err)
		}
		raw, err = json.Marshal(older["turns"])
		if err != nil || !strings.Contains(string(raw), string(b.Ref.Run)) || strings.Contains(string(raw), "peer message") {
			t.Fatalf("older turns: %s %v", raw, err)
		}
		w := runWrite(t, r.fx, run.ID, r.lease(t, run.ID))
		peerPark(t, r, w, a.Branch)
		if r.pendingTurns(t, a.Branch) != 1 || len(notices(t, r.fx, a.Branch)) != 0 {
			t.Fatal("reply did not arrive as ordinary input")
		}
	})
}

func TestReadSessionPagesForkHistory(t *testing.T) {
	rigs(t, func(t *testing.T, r *rig) {
		parent := answered(t, r.fx, "at-fork")
		child := spawn(t, r, parent, runapp.DelegationIntent{Task: "forked work", Title: "Fork", Fork: true, Background: true})
		reads := sessionReads(r.fx)
		read := func(cursor string) (string, string) {
			t.Helper()
			page, err := reads.Read(ctx, owner, runapp.ReadSessionOptions{Session: child.Branch, Cursor: cursor})
			if err != nil {
				t.Fatal(err)
			}
			turns, err := json.Marshal(page["turns"])
			if err != nil {
				t.Fatal(err)
			}
			next := page["page"].(map[string]any)["nextCursor"].(*string)
			if next == nil {
				return string(turns), ""
			}
			return string(turns), *next
		}
		first, cursor := read("")
		if !strings.Contains(first, string(child.ID)) || cursor == "" {
			t.Fatalf("latest fork page %s, cursor %q", first, cursor)
		}
		older, cursor := read(cursor)
		if !strings.Contains(older, "ok aat-fork") || !strings.Contains(older, `"status":"running"`) || cursor != "" {
			t.Fatalf("inherited page %s, cursor %q", older, cursor)
		}
	})
}
