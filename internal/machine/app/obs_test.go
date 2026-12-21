package app_test

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/machine/domain"
)

func TestConnectedCountTracksLifecycle(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	if got := a.ConnectedCount(); got != 0 {
		t.Fatalf("initial ConnectedCount = %d, want 0", got)
	}

	id1 := w.local(a)
	e1 := w.connect(a, id1, &conn{})
	if got := a.ConnectedCount(); got != 1 {
		t.Fatalf("after first connect ConnectedCount = %d, want 1", got)
	}

	// Reconnecting the same machine supersedes the previous entry without growing the count.
	e1b := w.connect(a, id1, &conn{})
	if got := a.ConnectedCount(); got != 1 {
		t.Fatalf("after reconnect ConnectedCount = %d, want 1", got)
	}

	id2, err := a.RegisterLocal(context.Background(), "bob", "install2", domain.Metadata{Hostname: "linux"})
	if err != nil {
		t.Fatalf("RegisterLocal second machine: %v", err)
	}
	e2 := w.connect(a, id2, &conn{})
	if got := a.ConnectedCount(); got != 2 {
		t.Fatalf("after second machine connect ConnectedCount = %d, want 2", got)
	}

	// Disconnecting a superseded epoch does not drop the newer connection.
	if err := a.Disconnect(context.Background(), id1, e1); err != nil {
		t.Fatalf("disconnect stale epoch: %v", err)
	}
	if got := a.ConnectedCount(); got != 2 {
		t.Fatalf("after stale disconnect ConnectedCount = %d, want 2", got)
	}

	if err := a.Disconnect(context.Background(), id1, e1b); err != nil {
		t.Fatalf("disconnect id1: %v", err)
	}
	if got := a.ConnectedCount(); got != 1 {
		t.Fatalf("after id1 disconnect ConnectedCount = %d, want 1", got)
	}

	if err := a.Disconnect(context.Background(), id2, e2); err != nil {
		t.Fatalf("disconnect id2: %v", err)
	}
	if got := a.ConnectedCount(); got != 0 {
		t.Fatalf("after id2 disconnect ConnectedCount = %d, want 0", got)
	}
}
