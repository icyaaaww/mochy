package proto

import "testing"

// Everything an installed daemon matches on is pinned here by its text, not
// by the constant's name: a renamed constant still passes a test that
// compares it with itself, and breaks every daemon already in the field.

// What a daemon does on a close is decided by the code's text: it stops for
// good on three of them and reconnects on the rest, so a code that moved
// between the two groups would strand or loop every installed daemon.
func TestCloseCodesAreFixed(t *testing.T) {
	for _, tc := range []struct {
		code  CloseCode
		text  string
		final bool
	}{
		{CloseRevoked, "revoked", true},
		{CloseReplaced, "replaced", true},
		{CloseProtocol, "protocol", true},
		{CloseUnavailable, "unavailable", false},
		{CloseReconnect, "reconnect", false},
		{CloseCode("a code from a newer server"), "a code from a newer server", false},
	} {
		if string(tc.code) != tc.text {
			t.Errorf("close code %q is written as %q", tc.text, tc.code)
		}
		if tc.code.Final() != tc.final {
			t.Errorf("%q: Final = %v, want %v", tc.text, tc.code.Final(), tc.final)
		}
	}
}

func TestMessageTypesPathsAndOutcomesAreFixed(t *testing.T) {
	for got, want := range map[string]string{
		string(TypeChallenge): "challenge", string(TypeHello): "hello", string(TypeWelcome): "welcome",
		string(TypeCall): "call", string(TypeCancel): "cancel", string(TypeChunk): "chunk",
		string(TypeAck): "ack", string(TypeClose): "close",
		string(OutcomeCompleted): "completed", string(OutcomeFailed): "failed",
		string(OutcomeCancelled): "cancelled", string(OutcomeTimedOut): "timed_out",
		PathPairStart: "/machine/v1/pair/start", PathPairPoll: "/machine/v1/pair/poll",
		PathPairFinalize: "/machine/v1/pair/finalize", PathConnect: "/machine/ws",
	} {
		if got != want {
			t.Errorf("%q is written as %q", want, got)
		}
	}
	if Current != (Version{Major: 1, Minor: 6}) {
		t.Errorf("the version written is %+v: a change needs a new protocol minor and a decision", Current)
	}
}

// The frames a daemon sends and receives after the handshake, which
// TestFramesAreFixed does not reach: one of each, written out by hand.
func TestFramesAfterTheHandshakeAreFixed(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    Message
		want string
	}{
		{"cancel", Message{Type: TypeCancel, Cancel: &Cancel{ID: "c1"}},
			`{"v":{"major":1,"minor":6},"t":"cancel","cancel":{"id":"c1"}}`},
		{"empty progress chunk", Message{Type: TypeChunk, Chunk: &Chunk{ID: "c1", Epoch: 3, Seq: 1}},
			`{"v":{"major":1,"minor":6},"t":"chunk","chunk":{"id":"c1","epoch":3,"seq":1}}`},
		{"chunk", Message{Type: TypeChunk, Chunk: &Chunk{ID: "c1", Epoch: 3, Seq: 2, Data: []byte("hi")}},
			`{"v":{"major":1,"minor":6},"t":"chunk","chunk":{"id":"c1","epoch":3,"seq":2,"data":"aGk="}}`},
		{"last chunk", Message{Type: TypeChunk, Chunk: &Chunk{ID: "c1", Epoch: 3, Seq: 3,
			End: &End{Outcome: OutcomeFailed, Detail: "no such file"}}},
			`{"v":{"major":1,"minor":6},"t":"chunk","chunk":{"id":"c1","epoch":3,"seq":3,` +
				`"end":{"outcome":"failed","detail":"no such file"}}}`},
		{"ack", Message{Type: TypeAck, Ack: &Ack{ID: "c1", Seq: 3}},
			`{"v":{"major":1,"minor":6},"t":"ack","ack":{"id":"c1","seq":3}}`},
		{"ack that drops", Message{Type: TypeAck, Ack: &Ack{ID: "c1", Seq: 0, Drop: true}},
			`{"v":{"major":1,"minor":6},"t":"ack","ack":{"id":"c1","seq":0,"drop":true}}`},
		{"close that stops the daemon", Message{Type: TypeClose, Close: &Close{Code: CloseRevoked, Reason: "revoked"}},
			`{"v":{"major":1,"minor":6},"t":"close","close":{"code":"revoked","reason":"revoked"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := Marshal(tc.m)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != tc.want {
				t.Fatalf("frame changed:\n got %s\nwant %s", b, tc.want)
			}
			back, err := Unmarshal([]byte(tc.want))
			if err != nil {
				t.Fatalf("the fixed frame is not read: %v", err)
			}
			again, err := Marshal(back)
			if err != nil || string(again) != tc.want {
				t.Fatalf("read and written again: %s %v", again, err)
			}
		})
	}
}
