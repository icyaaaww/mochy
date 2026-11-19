package app

import (
	"context"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/store"
)

// Listing collects the list changes of one writer Tx, in the order the
// writers made them, and folds them into the list as the Tx's last step
// (D-r3-14, D-r1-4): the tree version rows are the Tx's last locks and
// each tree is folded once however many writers touched it. The use case
// that opens the Tx calls Begin, hands the Listing to every writer it
// calls (through their Bind) and calls Flush last. Writers add changes
// already in activity's terms.
type Listing struct {
	tx      store.Tx
	bind    Binder
	changes []domain.Fact
}

// Begin starts the Listing of tx.
func (b Binder) Begin(tx store.Tx) *Listing { return &Listing{tx: tx, bind: b} }

// Tx is the writer Tx the Listing folds into.
func (l *Listing) Tx() store.Tx { return l.tx }

// Add records changes, after those added before.
func (l *Listing) Add(changes ...domain.Fact) { l.changes = append(l.changes, changes...) }

// Flush folds the changes added so far; a Tx that changed nothing in the
// list touches no activity row.
func (l *Listing) Flush(ctx context.Context) error {
	if len(l.changes) == 0 {
		return nil
	}
	in := l.changes
	l.changes = nil
	return NewApply().Do(ctx, l.bind(l.tx), in)
}
