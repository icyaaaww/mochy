package worker_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/worker"
	"github.com/mochyai/mochy/internal/store"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// hookTx is a Tx that keeps its OnCommit callbacks until the test commits.
type hookTx struct {
	store.TxSeal
	hooks []func()
}

func (h *hookTx) OnCommit(fn func())    { h.hooks = append(h.hooks, fn) }
func (h *hookTx) Done() <-chan struct{} { return nil }
func (h *hookTx) commit() {
	for _, fn := range h.hooks {
		fn()
	}
}

func itemIn(t *testing.T, state workdomain.ItemState, payload string) workdomain.Item {
	t.Helper()
	it, err := workdomain.RestoreItem(workdomain.ItemSnapshot{ID: "i9", Kind: toolsapp.KindAwait, FenceKey: "exec:x9", Payload: []byte(payload),
		State: state, Spec: workdomain.KindSpec{MaxAttempts: 1, Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Second}}})
	if err != nil {
		t.Fatal(err)
	}
	return *it
}

// A call whose item a stop voided before any attempt ran it has no process
// that was killed, so the process it would have owned is released once the
// give-up commits, and never before; a release that fails is logged, not
// dropped. An item given up in any other state releases nothing.
//
// Not parallel: the default logger is process-wide.
func TestStoppedCallReleaseRunsAfterCommitAndFailureIsLogged(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	errGone := errors.New("host is gone")
	for _, c := range []struct {
		name     string
		state    workdomain.ItemState
		release  bool
		released int
	}{
		{"voided by a stop", workdomain.Cancelled, true, 1},
		{"given up after attempts", workdomain.Dead, true, 0},
		{"voided with no release wired", workdomain.Cancelled, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			buf.Reset()
			var released [][]byte
			var release func(_ context.Context, payload []byte) error
			if c.release {
				release = func(_ context.Context, payload []byte) error { released = append(released, payload); return errGone }
			}
			tx := &hookTx{}
			terminal := worker.AwaitGivenUpTerminal(&kindUses{}, release)
			if err := terminal(t.Context(), tx, itemIn(t, c.state, "p9"), workdomain.ItemTerminated{State: c.state}, kernel.LeaseRef{}); err != nil {
				t.Fatal(err)
			}
			if len(released) != 0 {
				t.Fatalf("released %q before the commit", released)
			}
			tx.commit()
			if len(released) != c.released || c.released == 1 && string(released[0]) != "p9" {
				t.Fatalf("released %q, want %d release of the item's payload", released, c.released)
			}
			if logged := buf.String(); c.released == 1 != (strings.Contains(logged, "host is gone") && strings.Contains(logged, "i9")) {
				t.Fatalf("log %q, want the release error with the item once, and only for a release", logged)
			}
		})
	}
}
