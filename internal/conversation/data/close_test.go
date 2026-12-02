package data_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

func (f *fixture) closeRun(lease kernel.LeaseRef, b kernel.BranchID, expected kernel.Seq, failure *wire.Failure) ([]kernel.Pos, kernel.Seq, error) {
	var (
		closed []kernel.Pos
		head   kernel.Seq
	)
	err := f.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) (err error) {
		closed, head, err = f.st.CloseRunIn(ctx, tx, f.rec, b, "r", lease, expected, wire.ToolInterrupted, failure, f.node("end"))
		return err
	})
	return closed, head, err
}

// testCloseRun: two open calls close in one tool node each before the
// Failure, with their positions and the head after all entries; the
// history still reads as messages, one result per call.
func testCloseRun(t *testing.T, f *fixture) {
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	head, err := f.append(root, 1, &lease, user(f.node("u1"), "a"), calls(f.node("a1"), "r", "c1", "c2"))
	if err != nil {
		t.Fatal(err)
	}
	fail := &wire.Failure{Run: "r", OnNode: f.node("end"), Kind: "internal"}
	closed, got, err := f.closeRun(lease, root, head, fail)
	if err != nil {
		t.Fatal(err)
	}
	p := string(f.node("a1"))
	if want := []kernel.Pos{{Path: p, Index: 0}, {Path: p, Index: 1}}; !reflect.DeepEqual(closed, want) {
		t.Errorf("closed = %v, want %v", closed, want)
	}
	if got != head+3 {
		t.Errorf("head = %d, want %d", got, head+3)
	}
	v := f.fold(t, root)
	if len(v.OpenCalls) != 0 {
		t.Errorf("open calls left: %v", v.OpenCalls)
	}
	ends := v.Entries[len(v.Entries)-2:]
	for i, id := range []kernel.NodeID{f.node("end") + "-1", f.node("end")} {
		n := ends[i].Entry.(wire.Node)
		if n.ID != id || n.Role != wire.RoleTool || len(n.Parts) != 1 {
			t.Fatalf("closing node %d = %+v, want %s with one result", i, n, id)
		}
		if r := n.Parts[0].(wire.ToolResult); r.CallID != fmt.Sprintf("c%d", i+1) || r.Status != wire.ToolInterrupted {
			t.Errorf("result %s status %q", r.CallID, r.Status)
		}
	}
	if es := f.entries(t, root, head+1); len(es) != 3 || !isFailure(es[2], "r") {
		t.Errorf("entries after the call = %+v, want two tool nodes then the Failure", es)
	}
	h, err := f.conv.ReadMessages(context.Background(), root)
	if err != nil {
		t.Fatalf("ReadMessages after close: %v", err)
	}
	ms := messagesOf(t, wire.NewRegistry(), h)
	for i, m := range ms[len(ms)-2:] {
		if m.Msg.ToolCallID != fmt.Sprintf("c%d", i+1) || !m.Meta.IsError || m.Meta.Status != wire.ToolInterrupted {
			t.Errorf("message %d = %+v %+v", i, m.Msg, m.Meta)
		}
	}
}

// testCloseRunFailureOnly: with nothing open only the Failure is written;
// with nothing to write the head is returned unchanged.
func testCloseRunFailureOnly(t *testing.T, f *fixture) {
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	head, err := f.append(root, 1, &lease, user(f.node("u1"), "a"))
	if err != nil {
		t.Fatal(err)
	}
	closed, got, err := f.closeRun(lease, root, head, nil)
	if err != nil || closed != nil || got != head {
		t.Fatalf("nothing to write = %v, %d, %v; want nil, %d, nil", closed, got, err, head)
	}
	closed, got, err = f.closeRun(lease, root, head, &wire.Failure{Run: "r", OnNode: f.node("u1"), Kind: "internal"})
	if err != nil || closed != nil || got != head+1 {
		t.Fatalf("failure only = %v, %d, %v; want nil, %d, nil", closed, got, err, head+1)
	}
	if es := f.entries(t, root, head+1); len(es) != 1 || !isFailure(es[0], "r") {
		t.Errorf("entries after u1 = %+v, want only the Failure", es)
	}
}

// testCloseRunRejected: a stale expected or a lost lease writes nothing.
func testCloseRunRejected(t *testing.T, f *fixture) {
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	old := f.acquire(t, root)
	head, err := f.append(root, 1, &old, user(f.node("u1"), "a"), calls(f.node("a1"), "r", "c1"))
	if err != nil {
		t.Fatal(err)
	}
	fail := &wire.Failure{Run: "r", Kind: "internal"}
	if _, _, err := f.closeRun(old, root, head-1, fail); !errors.Is(err, domain.ErrSeqConflict) {
		t.Errorf("stale expected: %v, want ErrSeqConflict", err)
	}
	f.release(t, old)
	f.acquire(t, root)
	if _, _, err := f.closeRun(old, root, head, fail); !errors.Is(err, store.ErrLeaseLost) {
		t.Errorf("lost lease: %v, want ErrLeaseLost", err)
	}
	if v := f.fold(t, root); v.Head != head || len(v.OpenCalls) != 1 {
		t.Errorf("after rejections: head %d open %d, want %d and 1", v.Head, len(v.OpenCalls), head)
	}
}

// entries reads b's log from seq on.
func (f *fixture) entries(t *testing.T, b kernel.BranchID, from kernel.Seq) []wire.Entry {
	t.Helper()
	var out []wire.Entry
	f.do(t, func(r app.Repos) error {
		raw, err := r.Branches().ReadRange(context.Background(), b, from, from+100)
		if err != nil {
			return err
		}
		for _, x := range raw {
			e, err := wire.Upcast(x)
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return nil
	})
	return out
}

func isFailure(e wire.Entry, run kernel.RunID) bool {
	fl, ok := e.(wire.Failure)
	return ok && fl.Run == run
}
