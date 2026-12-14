package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Holds is store.Process's Hold verbatim: an import registers the writer
// key of the branch it writes before the Tx that takes it.
type Holds interface {
	Hold(ctx context.Context, key string) (held context.Context, done func())
}

// ImportItem is one conversation of an import request.
type ImportItem struct {
	Key string
	domain.ImportContent
}

// ImportResult is one item's outcome: the tree and branch written, the
// message numbers of its nodes, and whether an earlier request had already
// imported it; Err fails this item alone.
type ImportResult struct {
	Tree      kernel.TreeID
	Branch    kernel.BranchID
	Nos       []int64
	Duplicate bool
	Err       error
}

// Import imports conversations, each in one Tx through the same append a
// run's commit takes, so an imported branch reads as a written one. An
// item is idempotent on (owner, source, key) and the server's hash of its
// content: a repeat returns the first outcome, other content under the key
// is domain.ErrImportKeyConflict. A request counts against the owner's
// limit per minute, however many items it carries.
type Import struct {
	deps  Deps
	holds Holds
	limit int
}

// NewImport serves perMinute import requests per owner and minute; zero is
// domain.DefaultImportsPerMinute.
func NewImport(d Deps, h Holds, perMinute int) *Import {
	if perMinute == 0 {
		perMinute = domain.DefaultImportsPerMinute
	}
	return &Import{deps: d, holds: h, limit: perMinute}
}

// Do counts one request of p, then imports its n items in order, each
// built by item just before it is imported, so a refused request builds
// none (an item's images are stored as it is built). An item failing to
// build or import fails alone. A request over the limit is
// ErrImportRateLimited.
func (u *Import) Do(ctx context.Context, p kernel.Principal, source string, n int,
	item func(ctx context.Context, i int) (ImportItem, error)) ([]ImportResult, error) {
	var ok bool
	err := u.deps.inTx(ctx, func(r Repos) (err error) {
		ok, err = r.Imports().Take(ctx, p.Owner, u.deps.Clock.Now(), domain.ImportWindow, u.limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrImportRateLimited
	}
	out := make([]ImportResult, n)
	for i := range out {
		it, err := item(ctx, i)
		if err != nil {
			out[i] = ImportResult{Err: err}
			continue
		}
		out[i] = u.one(ctx, p.Owner, source, it)
	}
	return out, nil
}

func (u *Import) one(ctx context.Context, owner kernel.OwnerID, source string, it ImportItem) ImportResult {
	c := it.ImportContent
	c.Raw = sanitizeRaw(c.Raw)
	ik, entries, err := domain.NewImportKey(source, it.Key, c)
	if err != nil {
		return ImportResult{Err: err}
	}
	branch := c.Target
	if branch == "" {
		branch = kernel.NewID[kernel.BranchID]("")
	}
	held, done := u.holds.Hold(ctx, kernel.WriterKey(branch))
	defer done()
	var res ImportResult
	write := func(r Repos) (err error) {
		res, err = u.write(held, r, owner, ik, c, branch, entries)
		return err
	}
	err = u.deps.inTx(held, write)
	if errors.Is(err, errImportRace) {
		err = u.deps.inTx(held, write)
	}
	if err != nil {
		return ImportResult{Err: err}
	}
	return res
}

// write is one item's Tx: a receipt found answers it; else the content is
// checked, the target made or checked, its writer key taken, the entries
// appended at the times they record, the key released and the receipt
// written. A receipt another Tx wrote first is errImportRace, and the rerun
// finds it. The receipt is looked up before the content is checked: an
// import a later release accepted and wrote is answered with its receipt
// after a rollback, even when this release would not accept it anew.
func (u *Import) write(ctx context.Context, r Repos, owner kernel.OwnerID, ik domain.ImportKey, c domain.ImportContent,
	branch kernel.BranchID, entries []wire.Entry) (ImportResult, error) {
	rc, found, err := r.Imports().Find(ctx, owner, ik.Source(), ik.Key())
	if err != nil {
		return ImportResult{}, err
	}
	if found {
		if err := rc.Match(ik); err != nil {
			return ImportResult{}, err
		}
		return ImportResult{Tree: rc.Tree, Branch: rc.Branch, Nos: rc.Nos, Duplicate: true}, nil
	}
	probe, err := domain.RekeyImport(entries, "import", 1, func(int) kernel.NodeID { return kernel.NewID[kernel.NodeID]("") })
	if err != nil {
		return ImportResult{}, err
	}
	if err := domain.ValidateImport("import", probe); err != nil {
		return ImportResult{}, err
	}
	now := u.deps.Clock.Now()
	tree, err := u.target(ctx, r, owner, c, branch, now)
	if err != nil {
		return ImportResult{}, err
	}
	lease, err := r.Leases().Acquire(ctx, kernel.WriterKey(branch))
	if errors.Is(err, ErrLeaseHeld) {
		return ImportResult{}, ErrImportBusy
	}
	if err != nil {
		return ImportResult{}, err
	}
	v, err := r.Branches().WriteView(ctx, branch)
	if err != nil {
		return ImportResult{}, err
	}
	rekeyed, err := domain.RekeyImport(entries, branch, v.Head, func(int) kernel.NodeID { return kernel.NewID[kernel.NodeID]("") })
	if err != nil {
		return ImportResult{}, err
	}
	if len(c.ToolSnapshots) > 0 {
		if err := PutSnapshots(ctx, r, c.ToolSnapshots, now); err != nil {
			return ImportResult{}, err
		}
	}
	if needed := collectSnapshotHashesFromEntries(rekeyed); len(needed) > 0 {
		got, err := r.Snapshots().Get(ctx, needed)
		if err != nil {
			return ImportResult{}, err
		}
		for _, h := range needed {
			if _, ok := got[h]; !ok {
				return ImportResult{}, fmt.Errorf("%w: missing tool snapshot %s", domain.ErrImportMalformed, h)
			}
		}
	}
	committed, _, err := appendTo(ctx, r, v, v.Head, &lease, rekeyed, domain.ImportTimes(c.At, len(rekeyed), now), nil, true)
	if err != nil {
		// A delete that committed after the target was checked.
		return ImportResult{}, notFound(err)
	}
	if err := r.Leases().Release(ctx, lease); err != nil {
		return ImportResult{}, err
	}
	rc = domain.ImportReceipt{Key: ik, Owner: owner, Tree: tree, Branch: branch}
	for _, cm := range committed {
		if _, ok := cm.Entry.(wire.Node); ok {
			rc.Nos = append(rc.Nos, cm.No)
		}
	}
	inserted, err := r.Imports().Insert(ctx, rc)
	if err != nil {
		return ImportResult{}, err
	}
	if !inserted {
		return ImportResult{}, errImportRace
	}
	return ImportResult{Tree: tree, Branch: branch, Nos: rc.Nos}, nil
}

// target makes the new tree of an import without one, its root branch and
// the root's meta with c.Title, or checks that c.Target is a live branch
// of owner's: domain.ErrBranchNotFound or domain.ErrForbidden otherwise.
func (u *Import) target(ctx context.Context, r Repos, owner kernel.OwnerID, c domain.ImportContent,
	root kernel.BranchID, now time.Time) (kernel.TreeID, error) {
	if c.Target != "" {
		t, _, err := deletable(ctx, r, owner, c.Target)
		return t.ID(), err
	}
	tree := kernel.NewID[kernel.TreeID]("")
	if _, err := r.Trees().Insert(ctx, domain.NewTree(tree, owner, root, now)); err != nil {
		return "", err
	}
	genesis, v := domain.NewRootLog(owner, tree, root)
	row := domain.BranchRow{Tree: tree, Branch: root, Kind: wire.BranchUser, CreatedAt: now}
	if _, err := r.Branches().Genesis(ctx, row, genesis, v); err != nil {
		return "", err
	}
	facts := []wire.Fact{wire.BranchForked{Owner: owner, Tree: tree, Branch: root,
		Kind: wire.BranchUser, Origin: wire.ForkImport}}
	m := domain.NewMeta(root, wire.BranchUser, nil)
	if c.Title != "" {
		ev, err := m.SetTitle(domain.Title{Text: c.Title, Source: wire.TitleUser})
		if err != nil {
			return "", err
		}
		facts = append(facts, *ev)
	}
	if err := r.Metas().Insert(ctx, m); err != nil {
		return "", err
	}
	return tree, r.Facts().Publish(ctx, facts...)
}

// sanitizeRaw returns raw with each \u0000 escape in the bodies replaced by
// U+FFFD: imported content is stored the way a live write stores it.
func sanitizeRaw(raw []wire.RawEntry) []wire.RawEntry {
	out := make([]wire.RawEntry, len(raw))
	for i, r := range raw {
		out[i] = wire.RawEntry{Type: r.Type, Body: kernel.SanitizeJSON(r.Body)}
	}
	return out
}
