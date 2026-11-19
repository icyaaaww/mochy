package contracttest

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
)

// subscribe returns a subscription to p.HintTopic that has been seen to
// deliver: it publishes a probe Hint until one arrives.
func subscribe(t *testing.T, p Ports) <-chan store.Hint {
	t.Helper()
	p.NotApplicable.Need(t, "Hints", p.Hints != nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	probe := "agent-contract-probe-" + string(ownerOf(t, "p"))
	ch := p.Hints.Subscribe(ctx, p.HintTopic, probe)
	deadline := time.Now().Add(hintWait)
	for time.Now().Before(deadline) {
		must(t, "probe", p.Tx.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			return p.Hints.Publish(tx, probe, nil)
		}))
		if waitHint(ch, probe, nil, 200*time.Millisecond) {
			return ch
		}
	}
	t.Fatal("subscription never delivered a probe Hint")
	return nil
}

// waitHint waits up to d for a Hint of topic whose payload contains part.
func waitHint(ch <-chan store.Hint, topic string, part []byte, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case h, ok := <-ch:
			if !ok {
				return false
			}
			if h.Topic == topic && bytes.Contains(h.Payload, part) {
				return true
			}
		case <-timer.C:
			return false
		}
	}
}

func expectHint(t *testing.T, p Ports, ch <-chan store.Hint, part string) {
	t.Helper()
	if !waitHint(ch, p.HintTopic, []byte(part), hintWait) {
		t.Fatalf("no %s Hint carrying %q after commit", p.HintTopic, part)
	}
}
