package data_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/files/app"
	filesdata "github.com/mochyai/mochy/internal/files/data"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// openTx is a Transactor that runs a use case in the Tx already open, so a
// hook inside one Tx can run a whole use case in it.
type openTx struct{ tx store.Tx }

func (o openTx) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, _ ...store.TxOption) error {
	return fn(ctx, o.tx)
}

// afterList is a Store that calls hook after every ListEntries, with the
// page it returned. On PG (READ COMMITTED) a commit between a use case's
// two statements is visible to the second, and a change made by the hook in
// the same Tx is visible to the statements after it in the same way.
type afterList struct {
	app.Store
	tx   store.Tx
	hook func(tx store.Tx, dir domain.Path, cursor string, page []domain.EntryView) error
}

func (s afterList) ListEntries(owner kernel.OwnerID, dir domain.Path, cursor string, limit int) ([]domain.EntryView, []domain.Path, string, error) {
	es, dirs, next, err := s.Store.ListEntries(owner, dir, cursor, limit)
	if err == nil {
		err = s.hook(s.tx, dir, cursor, es)
	}
	return es, dirs, next, err
}

// seedEntries writes one file at each path as a, in order, and returns the
// token of each.
func (f *fx) seedEntries(a domain.Actor, paths ...string) map[string]domain.EntryToken {
	f.t.Helper()
	write := app.NewWriteEntry(f.db, f.bind, f.blobs, f.clock, f.cfg)
	tokens := map[string]domain.EntryToken{}
	for _, p := range paths {
		dp, err := domain.ParsePath(p)
		must(f.t, "path "+p, err)
		v, err := write.Do(f.t.Context(), app.WriteRequest{Actor: a, Path: dp, Data: []byte(p), MediaType: "text/plain"})
		must(f.t, "write "+p, err)
		tokens[p] = v.Token
	}
	return tokens
}

// below lists the paths of owner's entries at or below dir.
func below(t *testing.T, db store.DB, owner kernel.OwnerID, dir string) []string {
	t.Helper()
	d, err := domain.ParseDir(dir)
	must(t, "dir "+dir, err)
	es, err := read(t, db, func(s app.Store) ([]domain.EntryView, error) {
		es, _, _, err := s.ListEntries(owner, d, "", 1000)
		return es, err
	})
	must(t, "list "+dir, err)
	return paths(es)
}

// wantReleased fails unless every object of tokens is Released with a
// released-stage reclaim item queued: no deleted file leaves its blob.
func wantReleased(t *testing.T, f *fx, owner kernel.OwnerID, tokens map[string]domain.EntryToken) {
	t.Helper()
	var ids []domain.ObjectID
	for _, tok := range tokens {
		ids = append(ids, domain.ObjectID(tok))
	}
	objs, err := read(t, f.db, func(s app.Store) ([]domain.Object, error) { return s.Objects(owner, ids) })
	must(t, "objects", err)
	if len(objs) != len(ids) {
		t.Fatalf("%d of %d objects found", len(objs), len(ids))
	}
	queued := jobs(t, f.db)
	for _, o := range objs {
		if o.State() != domain.Released {
			t.Errorf("object %s is %s, want Released", o.ID(), o.State())
		}
		if _, ok := queued[string(o.ID())+"@released"]; !ok {
			t.Errorf("object %s has no released reclaim item", o.ID())
		}
	}
}

// DeleteTree removes a folder in batches, each read as a page and then
// entry by entry. An entry another writer removed between those two reads
// is already gone, which is what DeleteTree wants: the rest of its batch is
// still removed, and a success leaves nothing below the folder. The hook
// removes the middle entry of every page right after it is listed, so
// each of the two batches meets one.
func TestDeleteTreeSurvivesEntriesRemovedMeanwhile(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		var files []string
		for i := range 205 { // more than the 200 entries of one batch
			files = append(files, fmt.Sprintf("proj/f%03d.txt", i))
		}
		tokens := f.seedEntries(u1, files...)
		f.seedEntries(u1, "proj", "proj2/keep.txt") // a file named like the folder, and a sibling folder
		f.seedEntries(u2, "proj/theirs.txt")

		pages := map[string]bool{}
		hook := func(tx store.Tx, _ domain.Path, cursor string, page []domain.EntryView) error {
			v := page[len(page)/2] // the file named like dir sorts first, so never this one
			pages[cursor] = true
			return app.NewDeleteEntry(openTx{tx}, bind, f.clock, f.cfg).Do(t.Context(), u1, v.Path, v.Token, nil)
		}
		hooked := app.Binder{Rows: func(tx store.Tx) app.Store { return afterList{filesdata.Bind(tx), tx, hook} }, Work: txWork{}}
		dir, err := domain.ParsePath("proj")
		must(t, "path", err)
		must(t, "DeleteTree", app.NewDeleteTree(f.db, hooked, f.clock, f.cfg).Do(t.Context(), u1, dir))

		if len(pages) != 2 {
			t.Fatalf("hook ran on %d pages, want both batches", len(pages))
		}
		if got := below(t, db, u1.Owner, "proj"); len(got) != 1 || got[0] != "proj" {
			t.Fatalf("DeleteTree succeeded and left %d entries below proj, want only the file named proj: %v", len(got), got[:min(len(got), 5)])
		}
		if got := below(t, db, u1.Owner, "proj2"); len(got) != 1 {
			t.Fatalf("the sibling folder holds %v", got)
		}
		if got := below(t, db, u2.Owner, "proj"); len(got) != 1 {
			t.Fatalf("another owner's folder holds %v", got)
		}
		wantReleased(t, f, u1.Owner, tokens)
	})
}

// DeleteTree racing DeleteEntry calls on the same files, many rounds: a
// DeleteTree that returns success leaves nothing below the folder; one
// that loses a compare-and-set to a deleter says so (ErrVersionConflict)
// and then succeeds on a retry; and whoever removed each file, its object
// ends Released with its reclaim queued. The deleters' errors are the same
// two outcomes of losing the race.
func TestDeleteTreeRacesDeleteEntry(t *testing.T) {
	const rounds, perRound = 60, 6
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		tree := app.NewDeleteTree(f.db, f.bind, f.clock, f.cfg)
		del := app.NewDeleteEntry(f.db, f.bind, f.clock, f.cfg)
		all := map[string]domain.EntryToken{}
		for r := range rounds {
			dir := fmt.Sprintf("race%d", r)
			var files []string
			for i := range perRound {
				files = append(files, fmt.Sprintf("%s/f%d.txt", dir, i))
			}
			tokens := f.seedEntries(u1, files...)
			for p, tok := range tokens {
				all[p] = tok
			}
			dp, err := domain.ParsePath(dir)
			must(t, "path", err)

			var wg sync.WaitGroup
			treeErr, delErrs := make(chan error, 1), make(chan error, perRound)
			start := make(chan struct{})
			wg.Go(func() { <-start; treeErr <- tree.Do(t.Context(), u1, dp) })
			wg.Go(func() {
				<-start
				for i := perRound - 1; i >= 0; i-- { // against the tree's order
					p := files[i]
					dpath, perr := domain.ParsePath(p)
					if perr != nil {
						delErrs <- perr
						continue
					}
					delErrs <- del.Do(t.Context(), u1, dpath, tokens[p], nil)
				}
			})
			close(start)
			wg.Wait()
			close(delErrs)

			for err := range delErrs {
				if err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrVersionConflict) {
					t.Fatalf("round %d: DeleteEntry: %v", r, err)
				}
			}
			switch err := <-treeErr; {
			case err == nil:
				if got := below(t, db, u1.Owner, dir); len(got) != 0 {
					t.Fatalf("round %d: DeleteTree succeeded and left %v", r, got)
				}
			case errors.Is(err, domain.ErrVersionConflict):
				must(t, fmt.Sprintf("round %d: retried DeleteTree", r), tree.Do(t.Context(), u1, dp))
				if got := below(t, db, u1.Owner, dir); len(got) != 0 {
					t.Fatalf("round %d: the retried DeleteTree left %v", r, got)
				}
			default:
				t.Fatalf("round %d: DeleteTree: %v", r, err)
			}
		}
		wantReleased(t, f, u1.Owner, all)
	})
}
