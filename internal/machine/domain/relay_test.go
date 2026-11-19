package domain

import (
	"bytes"
	"errors"
	"testing"
)

// The payload is the request line as JSON, then the body as is.
func TestRelayPayloadLayout(t *testing.T) {
	body := []byte("{\"a\":1}\nline two\x00")
	p, err := EncodeRelay(RelayRequest{Method: "POST", URL: "https://api.example.com/v1/chat", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	line, rest, ok := bytes.Cut(p, []byte{'\n'})
	if !ok || string(line) != `{"method":"POST","url":"https://api.example.com/v1/chat"}` || !bytes.Equal(rest, body) {
		t.Fatalf("payload %q", p)
	}
}

// How each ending of a relay call fails: a lost machine, a machine that
// went offline before dispatch, and a caller's lease taken over are the
// path's; the rest are the upstream's. Only what provably never left is
// not sent.
func TestRelayFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		o          Outcome
		head       bool
		sent, path bool
	}{
		{"lost", Lost(), true, true, true},
		{"offline before dispatch", Failed(FailureOffline), false, false, true},
		{"revoked before dispatch", Failed(FailureRevoked), false, false, true},
		{"caller lost", Cancelled(CancelCallerLost), true, true, true},
		{"timed out", TimedOut(), false, true, false},
		{"cancelled", Cancelled(CancelRequested), true, true, false},
		{"truncated", Failed(FailureTruncated), true, true, false},
		{"broke off after the head", OpFailed("response broke off"), true, true, false},
		{"failed before the head", OpFailed("relay payload"), false, false, false},
	} {
		e := RelayFailure(tc.o, tc.head)
		if e == nil || e.Sent != tc.sent || e.Path != tc.path || !errors.Is(e, ErrRelay) {
			t.Errorf("%s: %+v", tc.name, e)
		}
	}
	if RelayFailure(Completed(), true) != nil {
		t.Error("completed is no failure")
	}
	if RelayBodyBudget(32<<20) != 24<<20-64<<10 {
		t.Errorf("budget %d", RelayBodyBudget(32<<20))
	}
}
