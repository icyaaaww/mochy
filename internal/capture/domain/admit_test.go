package domain

import (
	"encoding/json"
	"testing"
	"time"
)

var c0 = time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)

// ledgerOf opens and closes periods: on at each even index, off at each odd.
func ledgerOf(switches ...time.Time) ConsentLedger {
	l := NewConsentLedger("alice")
	for i, at := range switches {
		if i%2 == 0 {
			l.OptIn(at)
		} else {
			l.OptOut(at)
		}
	}
	return l
}

func TestConsentPeriodsCoverCaptureTime(t *testing.T) {
	l := ledgerOf(c0, c0.Add(time.Hour), c0.Add(2*time.Hour))
	for _, c := range []struct {
		at      time.Time
		covered bool
	}{
		{c0.Add(-time.Second), false},
		{c0, true},
		{c0.Add(59 * time.Minute), true},
		{c0.Add(time.Hour), false},
		{c0.Add(90 * time.Minute), false},
		{c0.Add(2 * time.Hour), true},
		{c0.Add(48 * time.Hour), true},
	} {
		if got := l.ConsentedAt(c.at); got != c.covered {
			t.Errorf("ConsentedAt(%s) = %v, want %v", c.at.Sub(c0), got, c.covered)
		}
	}
	if l.StartedBy(c0.Add(-time.Second)) || !l.StartedBy(c0.Add(90*time.Minute)) {
		t.Error("StartedBy must report whether any opt-in began by the time")
	}
	if none := NewConsentLedger("bob"); none.ConsentedAt(c0) || none.StartedBy(c0) {
		t.Error("no history means never opted in")
	}
}

func TestConsentAdmitsMarkersOnlyAfterOptIn(t *testing.T) {
	l := ledgerOf(c0, c0.Add(time.Hour))
	if !l.Admits(c0.Add(time.Minute), false) || l.Admits(c0.Add(2*time.Hour), false) {
		t.Error("content is admitted exactly inside a period")
	}
	if !l.Admits(c0.Add(2*time.Hour), true) || l.Admits(c0.Add(-time.Minute), true) {
		t.Error("a marker is admitted once the user had opted in, never before")
	}
}

func serverEvent(id string, at time.Time) Event {
	return Event{Identity: Identity{UserID: "alice", RunID: "run"}, ID: id, RecordingID: "run", Source: "server", Kind: "llm_response_body", At: at}
}

func TestAdmitServerJudgesByConsentLog(t *testing.T) {
	l := ledgerOf(c0, c0.Add(time.Hour), c0.Add(2*time.Hour))
	t.Run("inside consent is kept whole", func(t *testing.T) {
		kept, dropped := AdmitServer([]Event{serverEvent("a", c0), serverEvent("b", c0.Add(time.Minute))}, l)
		if len(kept) != 2 || dropped {
			t.Fatalf("kept %v dropped=%v", kept, dropped)
		}
	})
	t.Run("outside consent is dropped", func(t *testing.T) {
		kept, dropped := AdmitServer([]Event{
			serverEvent("before", c0.Add(-time.Second)),
			serverEvent("in", c0.Add(time.Minute)),
			serverEvent("paused", c0.Add(90*time.Minute)),
			serverEvent("resumed", c0.Add(3*time.Hour)),
		}, l)
		if len(kept) != 2 || kept[0].ID != "in" || kept[1].ID != "resumed" || !dropped {
			t.Fatalf("kept %v dropped=%v", kept, dropped)
		}
	})
	t.Run("a user who never opted in keeps nothing", func(t *testing.T) {
		kept, dropped := AdmitServer([]Event{serverEvent("a", c0)}, NewConsentLedger("alice"))
		if len(kept) != 0 || !dropped {
			t.Fatalf("kept %v dropped=%v", kept, dropped)
		}
	})
	t.Run("loss report judged by the time of what it lost", func(t *testing.T) {
		inside := Event{Identity: Identity{UserID: "alice"}, ID: "l1", RecordingID: "run", Source: "server", Kind: "recording_error", At: c0.Add(time.Minute)}
		after := inside
		after.ID, after.At = "l2", c0.Add(90*time.Minute)
		kept, _ := AdmitServer([]Event{inside, after}, l)
		if len(kept) != 1 || kept[0].ID != "l1" {
			t.Fatalf("admitted %#v", kept)
		}
	})
}

func TestSessionReadsAndRejectReason(t *testing.T) {
	l := ledgerOf(c0, c0.Add(time.Hour))
	apiReq := func(conn, method, rawURL string) Event {
		meta, _ := json.Marshal(map[string]string{"method": method, "url": rawURL})
		return Event{
			ID: "req-" + conn, Kind: KindAPIRequest, ConnectionID: conn,
			At: c0.Add(time.Minute), Meta: meta,
		}
	}
	apiResp := func(conn string) Event {
		return Event{ID: "resp-" + conn, Kind: KindAPIResponse, ConnectionID: conn, At: c0.Add(time.Minute)}
	}
	anchor := Event{
		Identity: Identity{ThreadID: "t1", SessionID: "b1"},
		ID:       "open", Kind: KindStreamOpen, At: c0.Add(time.Minute),
	}

	events := []Event{
		anchor,
		apiReq("legacy-own", "GET", "/api/v1/sessions/b1"),
		apiResp("legacy-own"),
		apiReq("native-msg-own", "GET", "/api/branches/b1/messages"),
		apiResp("native-msg-own"),
		apiReq("native-hist-own", "GET", "/api/branches/b1/history"),
		apiResp("native-hist-own"),
		apiReq("new-tree", "POST", "/api/trees"),
		apiResp("new-tree"),
		apiReq("fork-own", "POST", "/api/trees/t1/fork"),
		apiResp("fork-own"),
		apiReq("send-own", "POST", "/api/branches/b1/messages"),
		apiResp("send-own"),
		apiReq("send-now-own", "POST", "/api/branches/b1/send-now"),
		apiResp("send-now-own"),
		apiReq("continue-own", "POST", "/api/branches/b1/continue"),
		apiResp("continue-own"),
		apiReq("regen-own", "POST", "/api/branches/b1/regenerate"),
		apiResp("regen-own"),
		// Disallowed: foreign ids or non-allowlisted endpoints.
		apiReq("foreign-branch", "GET", "/api/branches/b-other/messages"),
		apiResp("foreign-branch"),
		apiReq("foreign-fork", "POST", "/api/trees/t-other/fork"),
		apiResp("foreign-fork"),
		apiReq("foreign-send", "POST", "/api/branches/b-other/messages"),
		apiResp("foreign-send"),
		apiReq("other-api", "GET", "/api/models"),
		apiResp("other-api"),
	}

	reads := SessionReads(events)
	wantAdmitted := map[string]bool{
		"legacy-own": true, "native-msg-own": true, "native-hist-own": true,
		"new-tree": true, "fork-own": true, "send-own": true,
		"send-now-own": true, "continue-own": true, "regen-own": true,
	}
	for _, e := range events {
		if e.Kind != KindAPIRequest && e.Kind != KindAPIResponse {
			continue
		}
		got := RejectReason(e, reads, l, 0)
		want := RejectKind
		if wantAdmitted[e.ConnectionID] {
			want = ""
		}
		if got != want {
			t.Errorf("%s (%s): RejectReason = %q, want %q", e.ID, e.ConnectionID, got, want)
		}
	}

	// POST /api/trees is admitted even in a turn whose events carry no thread/session id yet.
	noIDTurn := []Event{apiReq("bare-tree", "POST", "/api/trees"), apiResp("bare-tree")}
	bareReads := SessionReads(noIDTurn)
	if !bareReads["bare-tree"] || RejectReason(noIDTurn[0], bareReads, l, 0) != "" {
		t.Fatalf("POST /api/trees without thread/session id was rejected: reads=%v", bareReads)
	}
}
