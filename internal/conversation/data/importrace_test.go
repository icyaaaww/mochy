package data_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// count runs a SELECT COUNT(*) on a snapshot of the store.
func (f *fixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	err := f.db.Read(context.Background(), func(_ context.Context, rh store.Snapshot) error {
		return query.Of(rh).QueryRow(sql, args...).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// testImportSameKeyOtherContentRace: six imports of one key race, three with
// one content and three with another. The key goes to whichever commits its
// receipt first: that content is imported once and answered as a repeat to
// its other two, the other content is refused with ErrImportKeyConflict
// every time, and the refused attempts leave no tree behind (their Tx rolled
// back with the receipt they lost).
func testImportSameKeyOtherContentRace(t *testing.T, f *fixture) {
	owner := kernel.OwnerID(f.id + "-o")
	texts := []string{"first content", "second content"}
	const perContent = 3
	type outcome struct {
		text string
		res  app.ImportResult
	}
	var mu sync.Mutex
	var outcomes []outcome
	var wg sync.WaitGroup
	for i, text := range texts {
		item := f.importItem("k", "", encodeAll(t, user(f.node(fmt.Sprintf("n%d", i)), text)))
		for range perContent {
			wg.Go(func() {
				res := f.importAs(owner, item)
				mu.Lock()
				outcomes = append(outcomes, outcome{text, res})
				mu.Unlock()
			})
		}
	}
	wg.Wait()

	var winner, imported app.ImportResult
	var wonText string
	inserted := 0
	for _, o := range outcomes {
		if o.res.Err != nil {
			continue
		}
		if wonText != "" && o.text != wonText {
			t.Fatalf("both contents were imported under one key: %q and %q", wonText, o.text)
		}
		wonText, winner = o.text, o.res
		if !o.res.Duplicate {
			inserted++
			imported = o.res
		}
	}
	if wonText == "" || inserted != 1 {
		t.Fatalf("outcomes %+v: want one content imported by exactly one request", outcomes)
	}
	for _, o := range outcomes {
		switch {
		case o.text == wonText:
			if o.res.Err != nil || o.res.Tree != winner.Tree || o.res.Branch != winner.Branch {
				t.Errorf("%q: %+v, want the import %+v or a repeat of it", o.text, o.res, imported)
			}
		case !errors.Is(o.res.Err, domain.ErrImportKeyConflict):
			t.Errorf("%q: %+v, want ErrImportKeyConflict", o.text, o.res)
		}
	}
	if n := f.count(t, "SELECT COUNT(*) FROM conv_trees WHERE owner = ?", string(owner)); n != 1 {
		t.Errorf("%d trees for the owner, want 1: a refused import left its tree", n)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM conv_imports WHERE owner = ?", string(owner)); n != 1 {
		t.Errorf("%d receipts for the owner, want 1", n)
	}
	if v := f.fold(t, imported.Branch); v.Head != 2 || len(v.Entries) != 1 {
		t.Errorf("imported branch head %d with %d nodes, want the winner's one node", v.Head, len(v.Entries))
	}
}

// testImportRefusedWritesNothing: an import onto a branch that a run holds
// is ErrImportBusy, and onto a deleted one ErrBranchNotFound; neither writes
// an entry or a receipt, so the same import goes through once the branch is
// free (old TestConversationImportRepoAppendOwnershipAndConcurrentLinearity).
func testImportRefusedWritesNothing(t *testing.T, f *fixture) {
	receipts := func() int {
		return f.count(t, "SELECT COUNT(*) FROM conv_imports WHERE key LIKE ?", f.id+"%")
	}
	tree, root := f.tree("busy"), f.branch("busy")
	f.openRoot(t, tree, root)
	before := f.fold(t, root).Head
	lease := f.acquire(t, root)
	it := f.importItem("onto-busy", root, encodeAll(t, assistant(f.node("b1"), "late")))
	if r := f.importAs("owner", it); !errors.Is(r.Err, app.ErrImportBusy) {
		t.Fatalf("branch held by a run: %+v, want ErrImportBusy", r)
	}
	if got := f.fold(t, root).Head; got != before || receipts() != 0 {
		t.Fatalf("a refused import wrote: head %d (was %d), %d receipts", got, before, receipts())
	}
	f.release(t, lease)
	r := f.importAs("owner", it)
	if r.Err != nil || r.Duplicate || r.Branch != root {
		t.Fatalf("the same import once the branch is free: %+v", r)
	}

	gone := f.branch("gone")
	f.openRoot(t, f.tree("gone"), gone)
	f.deleteBranch(t, gone)
	headGone := len(f.log(t, gone))
	if r := f.importAs("owner", f.importItem("onto-deleted", gone, encodeAll(t, user(f.node("g1"), "x")))); !errors.Is(r.Err, domain.ErrBranchNotFound) {
		t.Fatalf("deleted branch: %+v, want ErrBranchNotFound", r)
	}
	if got := len(f.log(t, gone)); got != headGone || receipts() != 1 {
		t.Fatalf("a refused import wrote: %d log entries (was %d), %d receipts, want only the one import above", got, headGone, receipts())
	}
}

// testImportQuotaRace: twelve requests of one owner arrive at once against a
// limit of five; exactly five are let through, in the window that opens with
// the first and again in the next one, and another owner's count is its own.
func testImportQuotaRace(t *testing.T, f *fixture) {
	owner := kernel.OwnerID(f.id + "-o")
	const limit, racers = 5, 12
	round := func(at time.Time, o kernel.OwnerID) (allowed int) {
		t.Helper()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for range racers {
			wg.Go(func() {
				var ok bool
				err := f.atomic().Do(context.Background(), func(r app.Repos) (err error) {
					ok, err = r.Imports().Take(context.Background(), o, at, time.Minute, limit)
					return err
				})
				if err != nil {
					t.Errorf("take: %v", err)
				}
				if ok {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		return allowed
	}
	for i, at := range []time.Time{t0, t0.Add(time.Minute + time.Second)} {
		if got := round(at, owner); got != limit {
			t.Errorf("window %d: %d of %d concurrent requests let through, want %d", i, got, racers, limit)
		}
	}
	if got := round(t0.Add(time.Minute+2*time.Second), owner+"2"); got != limit {
		t.Errorf("another owner: %d let through, want %d", got, limit)
	}
}
