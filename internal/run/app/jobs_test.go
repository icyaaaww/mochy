package app_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/obs"
	runapp "github.com/mochyai/mochy/internal/run/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func TestAttemptPayloadTraceParentRoundTrip(t *testing.T) {
	t.Parallel()
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

	withTP := runapp.AttemptPayload{
		Run:         "r1",
		Exec:        "x1",
		Branch:      "b1",
		Owner:       "o1",
		TraceParent: tp,
	}
	raw, err := runapp.EncodeAttempt(withTP)
	if err != nil {
		t.Fatalf("EncodeAttempt(with traceparent): %v", err)
	}
	got, err := runapp.DecodeAttempt(raw)
	if err != nil {
		t.Fatalf("DecodeAttempt(with traceparent): %v", err)
	}
	if got != withTP {
		t.Fatalf("DecodeAttempt = %+v, want %+v", got, withTP)
	}
	if gotTP := runapp.AttemptTraceParent(raw); gotTP != tp {
		t.Fatalf("AttemptTraceParent = %q, want %q", gotTP, tp)
	}

	withoutTP := runapp.AttemptPayload{
		Run:    "r1",
		Exec:   "x1",
		Branch: "b1",
		Owner:  "o1",
	}
	rawEmpty, err := runapp.EncodeAttempt(withoutTP)
	if err != nil {
		t.Fatalf("EncodeAttempt(without traceparent): %v", err)
	}
	if strings.Contains(string(rawEmpty), "traceparent") {
		t.Fatalf("empty TraceParent should be omitted, got %s", rawEmpty)
	}
	wantLegacy := []byte(`{"run":"r1","exec":"x1","branch":"b1","owner":"o1"}`)
	if !bytes.Equal(rawEmpty, wantLegacy) {
		t.Fatalf("wire bytes = %s, want %s", rawEmpty, wantLegacy)
	}
	if gotTP := runapp.AttemptTraceParent(rawEmpty); gotTP != "" {
		t.Fatalf("AttemptTraceParent(empty) = %q, want empty", gotTP)
	}
}

func TestAttemptTraceParentBadPayload(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "{", `{"run":"r1"}`, `{"run":"r1","exec":"x1"}`} {
		if got := runapp.AttemptTraceParent([]byte(raw)); got != "" {
			t.Errorf("AttemptTraceParent(%q) = %q, want empty", raw, got)
		}
	}
}

func TestAdmitPropagatesTraceParentToAttemptWork(t *testing.T) {
	t.Parallel()
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	rigs(t, func(t *testing.T, r *rig) {
		b1 := r.idle(t, "1").Branch
		tracedCtx := obs.WithRemoteTraceParent(ctx, tp)
		out, err := r.admission().Send(tracedCtx, p1, runapp.SendInput{Branch: b1, Key: "k-traced", Message: text("hi")})
		if err != nil {
			t.Fatalf("Send(traced): %v", err)
		}
		item, _, err := r.Work.Get(ctx, workapp.RefKey(runapp.KindAttempt, workdomain.DedupeKey(out.Run)))
		if err != nil {
			t.Fatalf("Work.Get(traced): %v", err)
		}
		if got := runapp.AttemptTraceParent(item.Payload()); got != tp {
			t.Fatalf("enqueued AttemptTraceParent = %q, want %q", got, tp)
		}

		b2 := r.idle(t, "2").Branch
		outPlain, err := r.admission().Send(ctx, p1, runapp.SendInput{Branch: b2, Key: "k-plain", Message: text("hi")})
		if err != nil {
			t.Fatalf("Send(plain): %v", err)
		}
		itemPlain, _, err := r.Work.Get(ctx, workapp.RefKey(runapp.KindAttempt, workdomain.DedupeKey(outPlain.Run)))
		if err != nil {
			t.Fatalf("Work.Get(plain): %v", err)
		}
		if got := runapp.AttemptTraceParent(itemPlain.Payload()); got != "" {
			t.Fatalf("plain AttemptTraceParent = %q, want empty", got)
		}
		if strings.Contains(string(itemPlain.Payload()), "traceparent") {
			t.Fatalf("plain payload should omit traceparent, got %s", itemPlain.Payload())
		}
	})
}
