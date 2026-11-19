package httpapi_test

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// mem is an in-memory Transactor, Binder and ListView: one owner's rows,
// receipts and tree versions, no CAS and no rollback. txs counts InTx
// calls.
type mem struct {
	entries  map[kernel.BranchID]domain.Entry
	receipts map[kernel.BranchID]domain.ReadReceipt
	versions map[kernel.TreeID]kernel.Seq
	txs      int
}

func newMem() *mem {
	return &mem{entries: map[kernel.BranchID]domain.Entry{}, receipts: map[kernel.BranchID]domain.ReadReceipt{},
		versions: map[kernel.TreeID]kernel.Seq{}}
}

type memTx struct{ store.TxSeal }

func (memTx) OnCommit(func())       {}
func (memTx) Done() <-chan struct{} { return nil }

func (m *mem) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, _ ...store.TxOption) error {
	m.txs++
	return fn(ctx, memTx{})
}

func (m *mem) Bind(store.Tx) app.Repos {
	return app.Repos{Entries: memEntries{m}, Receipts: memReceipts{m}, Trees: memTrees{m}, Publisher: memPub{}}
}

func (m *mem) project(fs ...domain.Fact) {
	defer func(n int) { m.txs = n }(m.txs)
	if err := m.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return app.NewApply().Do(ctx, m.Bind(tx), fs)
	}); err != nil {
		panic(err)
	}
}

type memEntries struct{ m *mem }

func (e memEntries) Get(_ context.Context, b kernel.BranchID) (domain.Entry, bool, error) {
	en, ok := e.m.entries[b]
	return en, ok, nil
}

func (e memEntries) ListByTree(_ context.Context, t kernel.TreeID) ([]domain.Entry, error) {
	var out []domain.Entry
	for _, b := range slices.Sorted(maps.Keys(e.m.entries)) {
		if en := e.m.entries[b]; en.Tree == t {
			out = append(out, en)
		}
	}
	return out, nil
}

func (e memEntries) Put(_ context.Context, en domain.Entry) error {
	e.m.entries[en.Branch] = en
	return nil
}

func (e memEntries) Remove(_ context.Context, _ kernel.OwnerID, b kernel.BranchID) error {
	delete(e.m.entries, b)
	return nil
}

type memReceipts struct{ m *mem }

func (r memReceipts) Get(_ context.Context, o kernel.OwnerID, b kernel.BranchID) (domain.ReadReceipt, app.Rev, error) {
	rc, ok := r.m.receipts[b]
	if !ok {
		return domain.NewReadReceipt(o, b), 0, nil
	}
	return rc, 1, nil
}

func (r memReceipts) Save(_ context.Context, rc domain.ReadReceipt, _ app.Rev) error {
	r.m.receipts[rc.Branch()] = rc
	return nil
}

type memTrees struct{ m *mem }

func (t memTrees) Bump(_ context.Context, _ kernel.OwnerID, tr kernel.TreeID) (kernel.Seq, error) {
	t.m.versions[tr]++
	return t.m.versions[tr], nil
}

func (t memTrees) Lock(_ context.Context, _ kernel.OwnerID, tr kernel.TreeID) (bool, error) {
	_, ok := t.m.versions[tr]
	return ok, nil
}

func (t memTrees) Drop(_ context.Context, _ kernel.OwnerID, tr kernel.TreeID) error {
	delete(t.m.versions, tr)
	return nil
}

type memPub struct{}

func (memPub) Changed(context.Context, kernel.OwnerID, kernel.TreeID) error { return nil }

func (m *mem) items(o kernel.OwnerID, t kernel.TreeID) []domain.ListItem {
	var out []domain.ListItem
	for _, b := range slices.Sorted(maps.Keys(m.entries)) {
		e := m.entries[b]
		if e.Owner == o && e.Listed && (t == "" || e.Tree == t) {
			rc, ok := m.receipts[b]
			if !ok {
				rc = domain.NewReadReceipt(o, b)
			}
			out = append(out, domain.NewListItem(e, rc))
		}
	}
	return out
}

func (m *mem) All(_ context.Context, o kernel.OwnerID) (domain.Snapshot, error) {
	var s domain.Snapshot
	for _, t := range slices.Sorted(maps.Keys(m.versions)) {
		if items := m.items(o, t); len(items) > 0 {
			s.Trees = append(s.Trees, domain.TreeView{Tree: t, Version: m.versions[t], Items: items})
		}
	}
	return s, nil
}

func (m *mem) Trees(context.Context, kernel.OwnerID, []kernel.TreeID) ([]domain.TreeView, error) {
	return nil, nil
}

func (m *mem) Stamps(context.Context, kernel.OwnerID) ([]domain.TreeStamp, error) { return nil, nil }

func (m *mem) Search(_ context.Context, o kernel.OwnerID, q string, limit int) ([]domain.ListItem, error) {
	items := slices.DeleteFunc(m.items(o, ""), func(it domain.ListItem) bool {
		return !strings.Contains(strings.ToLower(it.Title), strings.ToLower(q))
	})
	return items[:min(limit, len(items))], nil
}
