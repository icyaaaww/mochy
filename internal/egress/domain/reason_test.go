package domain

import (
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestReasonClassification(t *testing.T) {
	tests := []struct {
		r        Reason
		kind     Kind
		sentinel error
		path     bool
	}{
		{ReasonNoBrowserExecutor, KindNotReady, ErrNoExecutor, true},
		{ReasonBrowserExecutorExpired, KindNotReady, ErrNoExecutor, true},
		{ReasonMachineOffline, KindNotReady, ErrMachineUnavailable, true},
		{ReasonMachineRevoked, KindNotReady, ErrMachineUnavailable, true},
		{ReasonMachineNoRelay, KindNotReady, ErrMachineUnavailable, true},
		{ReasonMachineBusy, KindNotReady, ErrMachineUnavailable, true},
		{ReasonLocationInvalid, KindNotReady, ErrLocationInvalid, false},
		{ReasonDispatchTimeout, KindNotReady, ErrDispatchTimeout, true},
		{ReasonForbiddenHeader, KindBlocked, ErrForbiddenHeader, false},
		{ReasonPrivateNetwork, KindBlocked, ErrPrivateNetworkBlocked, false},
		{ReasonMixedContent, KindBlocked, ErrMixedContent, false},
		{ReasonInvalidRequest, KindBlocked, ErrInvalidRequest, false},
		{ReasonExecutorLost, KindInterrupted, ErrExecutorLost, true},
		{ReasonCallerLost, KindInterrupted, ErrCallerLost, true},
		{ReasonStreamBroken, KindInterrupted, ErrStreamBroken, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.r), func(t *testing.T) {
			if got := tt.r.Kind(); got != tt.kind {
				t.Fatalf("Kind() = %q, want %q", got, tt.kind)
			}
			if got := tt.r.Path(); got != tt.path {
				t.Fatalf("Path() = %v, want %v", got, tt.path)
			}
			e := Refuse(tt.r, "detail")
			if e.Kind != tt.kind || e.Reason != tt.r {
				t.Fatalf("Refuse = %+v", e)
			}
			if want := tt.kind == KindInterrupted; e.MaybeSent != want {
				t.Fatalf("MaybeSent = %v, want %v", e.MaybeSent, want)
			}
			if !errors.Is(e, tt.sentinel) {
				t.Fatalf("errors.Is(%v, %v) = false", e, tt.sentinel)
			}
		})
	}
	if len(tests) != len(reasons) {
		t.Fatalf("table covers %d reasons, classification has %d", len(tests), len(reasons))
	}
}

func TestReasonUnclassified(t *testing.T) {
	for _, r := range []Reason{"", ReasonReady, "made_up"} {
		if k := r.Kind(); k != "" {
			t.Fatalf("%q.Kind() = %q, want empty", r, k)
		}
		if e := Refuse(r, ""); e.Kind != KindInterrupted || !e.MaybeSent {
			t.Fatalf("Refuse(%q) = %+v, want Interrupted MaybeSent", r, e)
		}
	}
}

// The text of a send failure is its cause's, as the transport worded it:
// the SDK and the run show it to the user inside their own wording, so the
// class (Kind, Reason) never leads it. Without a cause the class is all
// there is to say.
func TestErrorTextIsTheCause(t *testing.T) {
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{"stream cut", &Error{Kind: KindInterrupted, MaybeSent: true, Err: io.ErrUnexpectedEOF}, "unexpected EOF"},
		{"dial failure", &Error{Kind: KindUnreachable, Err: errors.New("dial tcp: connection refused")}, "dial tcp: connection refused"},
		{"classified, with a reason", &Error{Kind: KindInterrupted, MaybeSent: true, Reason: ReasonStreamBroken, Err: io.ErrUnexpectedEOF}, "unexpected EOF"},
		{"refusal keeps its sentinel's words", Refuse(ReasonPrivateNetwork, "10.0.0.5"), "egress: private network blocked: 10.0.0.5"},
		{"no cause, a kind", &Error{Kind: KindInterrupted, MaybeSent: true}, "egress: interrupted"},
		{"no cause, a kind and a reason", &Error{Kind: KindInterrupted, Reason: ReasonCallerLost}, "egress: interrupted (caller_lost)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Fatalf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
	// Wrapped by a reader that names its own step, the class still does not
	// show.
	cut := fmt.Errorf("failed to receive stream chunk: %w", &Error{Kind: KindInterrupted, MaybeSent: true, Err: io.ErrUnexpectedEOF})
	if got, want := cut.Error(), "failed to receive stream chunk: unexpected EOF"; got != want {
		t.Fatalf("wrapped text = %q, want %q", got, want)
	}
}

func TestReadinessErr(t *testing.T) {
	if err := Ready().Err(); err != nil {
		t.Fatalf("Ready().Err() = %v", err)
	}
	if r := Ready(); !r.OK || r.Reason != ReasonReady {
		t.Fatalf("Ready() = %+v", r)
	}
	err := NotReady(ReasonMachineOffline, "m1").Err()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("Err() = %T, want *Error", err)
	}
	if e.Kind != KindNotReady || e.MaybeSent || e.Reason != ReasonMachineOffline {
		t.Fatalf("Err() = %+v", e)
	}
	if !errors.Is(err, ErrMachineUnavailable) {
		t.Fatalf("Err() does not wrap ErrMachineUnavailable: %v", err)
	}
}

func TestMachineReadiness(t *testing.T) {
	tests := []struct {
		name string
		m    MachineStatus
		want Reason
	}{
		{"ready", MachineStatus{Online: true, HasHttpRelay: true}, ReasonReady},
		{"reconnecting", MachineStatus{Reconnecting: true, HasHttpRelay: true}, ReasonReady},
		{"revoked wins over offline", MachineStatus{Revoked: true}, ReasonMachineRevoked},
		{"revoked while online", MachineStatus{Revoked: true, Online: true, HasHttpRelay: true}, ReasonMachineRevoked},
		{"revoked while reconnecting", MachineStatus{Revoked: true, Reconnecting: true, HasHttpRelay: true}, ReasonMachineRevoked},
		{"offline", MachineStatus{HasHttpRelay: true}, ReasonMachineOffline},
		{"no relay", MachineStatus{Online: true}, ReasonMachineNoRelay},
		{"reconnecting without relay", MachineStatus{Reconnecting: true}, ReasonMachineNoRelay},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MachineReadiness(tt.m)
			if got.Reason != tt.want || got.OK != (tt.want == ReasonReady) {
				t.Fatalf("MachineReadiness = %+v, want %q", got, tt.want)
			}
		})
	}
	if r := DirectReadiness(); !r.OK {
		t.Fatalf("DirectReadiness = %+v", r)
	}
}
