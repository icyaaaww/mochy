package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var ctx = context.Background()

var owner = kernel.Principal{Owner: "o1"}

func rootCmd(id kernel.ExecID) StartCmd {
	return StartCmd{ID: id, Kind: domain.KindRun, Delivery: domain.Foreground,
		Work: workdomain.ItemID("w-" + id), Owner: "o1", Branch: "b1", RootRun: "r1"}
}

func toolCmd(id, parent kernel.ExecID) StartCmd {
	return StartCmd{ID: id, Kind: domain.KindTool, Parent: parent, Delivery: domain.Foreground,
		Owner: "o1", Branch: "b1", RootRun: "r1"}
}

// claim stands in for work claiming an item: it acquires key.
func (h *harness) claim(t *testing.T, key string) kernel.LeaseRef {
	t.Helper()
	var l kernel.LeaseRef
	err := h.db.Do(ctx, func(u Unit) error {
		var err error
		l, err = h.d.Leases.Acquire(u.Tx(), key)
		return err
	})
	if err != nil {
		t.Fatalf("claim %s: %v", key, err)
	}
	return l
}

// startRoot starts a root run and opens its first attempt at round 1.
func (h *harness) startRoot(t *testing.T, id kernel.ExecID) *Attempt {
	t.Helper()
	if _, _, err := h.Start(ctx, rootCmd(id)); err != nil {
		t.Fatalf("Start root: %v", err)
	}
	a, err := h.OpenAttempt(ctx, id, h.claim(t, kernel.WriterKey("b1")), 1, false, nil)
	if err != nil {
		t.Fatalf("OpenAttempt root: %v", err)
	}
	return a
}

// startTool starts a foreground tool under parent and opens it adopted.
func (h *harness) startTool(t *testing.T, id kernel.ExecID, parent *Attempt) *Attempt {
	t.Helper()
	_, l, err := h.Start(ctx, toolCmd(id, parent.Exec()))
	if err != nil || l == nil {
		t.Fatalf("Start tool: %v lease %v", err, l)
	}
	a, err := h.OpenAttempt(ctx, id, *l, 0, false, parent)
	if err != nil {
		t.Fatalf("OpenAttempt tool: %v", err)
	}
	return a
}

func (h *harness) exec(t *testing.T, id kernel.ExecID) *domain.Execution {
	t.Helper()
	var e *domain.Execution
	h.db.view(func(st *fakeState) {
		var err error
		if e, err = domain.Restore(st.execs[id].snap); err != nil {
			t.Fatalf("restore %s: %v", id, err)
		}
	})
	return e
}

func (h *harness) chunks(id kernel.ExecID) []domain.Chunk {
	var cs []domain.Chunk
	h.db.view(func(st *fakeState) { cs = append(cs, st.streams[id].chunks...) })
	return cs
}

func kinds(cs []domain.Chunk) []domain.ChunkKind {
	out := make([]domain.ChunkKind, len(cs))
	for i, c := range cs {
		out[i] = c.Kind
	}
	return out
}

func payloads(ss ...string) [][]byte {
	out := make([][]byte, len(ss))
	for i, s := range ss {
		out[i] = []byte(s)
	}
	return out
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if want == nil && got != nil || want != nil && !errors.Is(got, want) {
		t.Fatalf("err = %v, want %v", got, want)
	}
}
