package hintbus

import (
	"testing"

	"github.com/mochyai/mochy/internal/store"
)

// Ports the slow-consumer half of TestSlowConsumerDisconnectAndPayloadLimit:
// a full subscriber never blocks the publisher, and the Hints it loses
// become one Resync so it knows to re-read.
func TestDeliverOverflowResync(t *testing.T) {
	ch := make(chan store.Hint, 3)
	for i := range 10 {
		Deliver(ch, store.Hint{Topic: "t", Payload: []byte{byte(i)}})
	}
	if len(ch) != 3 {
		t.Fatalf("buffer holds %d, want 3", len(ch))
	}
	var got []string
	for range 3 {
		h := <-ch
		got = append(got, h.Topic)
	}
	if got[0] != "t" || got[1] != "t" || got[2] != store.ResyncTopic {
		t.Fatalf("delivered %v, want two Hints then a Resync", got)
	}
	Deliver(ch, store.Hint{Topic: "t"})
	if h := <-ch; h.Topic != "t" {
		t.Fatalf("after draining %q, want the Hint", h.Topic)
	}
}
