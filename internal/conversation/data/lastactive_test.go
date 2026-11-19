package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// writeClock gives appendOne's writes their times: one second apart and in
// the order they are made, from a date after every write the other cases
// make with the database's own clock. Which branch was written last then
// never depends on that clock's resolution.
var writeClock = logicalclock.New(time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC))

func nextWriteTime() time.Time {
	writeClock.AdvanceTo(writeClock.Now().Add(time.Second))
	return writeClock.Now()
}

// appendOne appends one user node to b at head, recorded at the next write
// time, and returns the new head. It goes through the branch repository
// because the use case records the database's clock.
func (f *fixture) appendOne(t *testing.T, b kernel.BranchID, head kernel.Seq, n kernel.NodeID) kernel.Seq {
	t.Helper()
	l := f.acquire(t, b)
	defer f.release(t, l)
	var next kernel.Seq
	f.do(t, func(r app.Repos) error {
		ctx := context.Background()
		v, err := r.Branches().WriteView(ctx, b)
		if err != nil {
			return err
		}
		nos, err := r.Branches().NextNos(ctx, 1)
		if err != nil {
			return err
		}
		nv, cs, _, err := v.AppendNumbered(head, &l, []wire.Entry{user(n, string(n))}, nil, nos)
		if err != nil {
			return err
		}
		cs[0].At = nextWriteTime()
		next = nv.Head
		return r.Branches().Append(ctx, b, head, &l, nv, cs)
	})
	return next
}

func (f *fixture) lastActive(owner kernel.OwnerID, tree kernel.TreeID) (kernel.BranchID, error) {
	return f.conv.LastActiveBranch(context.Background(), owner, tree)
}

// testLastActive ports GetLastActiveSessionID: of three branches the one
// whose newest node is newest wins, whatever the creation order; a branch
// without a node of its own ranks last; a deleted tree is ErrTreeNotFound,
// another owner's ErrForbidden.
func testLastActive(t *testing.T, f *fixture) {
	tree, root, a, b := f.tree("t"), f.branch("r"), f.branch("a"), f.branch("b")
	f.openRoot(t, tree, root)
	if got, err := f.lastActive("owner", tree); err != nil || got != root {
		t.Fatalf("fresh tree: %q, %v; want the root", got, err)
	}
	rh := f.appendOne(t, root, 1, f.node("u1"))
	f.fork(t, root, f.node("u1"), a)
	f.fork(t, root, f.node("u1"), b)
	if got, err := f.lastActive("owner", tree); err != nil || got != root {
		t.Fatalf("forks without nodes: %q, %v; want the root", got, err)
	}
	bh := f.appendOne(t, b, 1, f.node("b1"))
	ah := f.appendOne(t, a, 1, f.node("a1"))
	f.appendOne(t, root, rh, f.node("u2"))
	steps := []struct {
		name string
		b    kernel.BranchID
		head *kernel.Seq
		want kernel.BranchID
	}{
		{"root written last", "", nil, root},
		{"b written last", b, &bh, b},
		{"a written last", a, &ah, a},
	}
	for i, s := range steps {
		if s.head != nil {
			*s.head = f.appendOne(t, s.b, *s.head, f.node("n"+string(rune('0'+i))))
		}
		if got, err := f.lastActive("owner", tree); err != nil || got != s.want {
			t.Fatalf("%s: %q, %v; want %q", s.name, got, err, s.want)
		}
	}
	if _, err := f.lastActive("other", tree); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("other owner: %v, want ErrForbidden", err)
	}
	f.deleteBranch(t, a)
	if got, err := f.lastActive("owner", tree); err != nil || got != b {
		t.Fatalf("after deleting a: %q, %v; want b", got, err)
	}
	f.deleteBranch(t, b)
	f.deleteBranch(t, root)
	if _, err := f.lastActive("owner", tree); !errors.Is(err, domain.ErrTreeNotFound) {
		t.Fatalf("deleted tree: %v, want ErrTreeNotFound", err)
	}
	if _, err := f.lastActive("owner", f.tree("none")); !errors.Is(err, domain.ErrTreeNotFound) {
		t.Fatalf("unknown tree: %v, want ErrTreeNotFound", err)
	}
}

// recent is the owner's branches active within [from, to], newest first.
func (f *fixture) recent(t *testing.T, owner kernel.OwnerID, except kernel.BranchID, from, to time.Time) []kernel.BranchID {
	t.Helper()
	var out []kernel.BranchID
	f.do(t, func(r app.Repos) error {
		got, err := app.NewRecentBranches(r.Trees()).Do(context.Background(), owner, except, from, to, 10)
		for _, a := range got {
			out = append(out, a.Branch)
		}
		return err
	})
	return out
}

// testRecentBranches: a session's last activity is its last log event, an
// imported session's included, whatever ran on it; the window, the
// excepted branch, deleted branches and other owners are left out.
func testRecentBranches(t *testing.T, f *fixture) {
	far := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	given := time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)
	it := f.importItem("recent", "", encodeAll(t, user("r1", "hi"), assistant("r2", "hello")))
	it.At = []time.Time{given.Add(-time.Hour), given}
	owner := kernel.OwnerID(f.id)
	imp := f.importAs(owner, it)
	if imp.Err != nil {
		t.Fatal(imp.Err)
	}
	if got := f.recent(t, owner, "", given.Add(-time.Minute), given.Add(time.Minute)); len(got) != 1 || got[0] != imp.Branch {
		t.Fatalf("recent %v, want the imported session at its own last time", got)
	}
	if got := f.recent(t, owner, "", given.Add(time.Second), far); len(got) != 0 {
		t.Fatalf("recent after its last activity %v", got)
	}
	if got := f.recent(t, owner, imp.Branch, time.Unix(0, 0), far); len(got) != 0 {
		t.Fatalf("recent without the current %v", got)
	}
	tree, root, a := f.tree("rt"), f.branch("rr"), f.branch("ra")
	f.openRoot(t, tree, root)
	f.appendOne(t, root, 1, f.node("ru1"))
	f.fork(t, root, f.node("ru1"), a)
	f.appendOne(t, a, 1, f.node("ra1"))
	if got := f.recent(t, "owner", "", time.Unix(0, 0), far); len(got) < 2 || got[0] != a {
		t.Fatalf("recent %v, want a, the last written, first", got)
	}
	f.deleteBranch(t, a)
	for _, b := range f.recent(t, "owner", "", time.Unix(0, 0), far) {
		if b == a || b == imp.Branch {
			t.Fatalf("recent lists %s", b)
		}
	}
}
