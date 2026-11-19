package domain

import (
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
