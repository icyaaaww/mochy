package app

import (
	"context"
	"errors"
	"slices"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

type fakeExecs struct{ u *fakeUnit }

func (r fakeExecs) row(id kernel.ExecID) (*domain.Execution, Version, error) {
	row, ok := r.u.st.execs[id]
	if !ok {
		return nil, 0, ErrNotFound
	}
	e, err := domain.Restore(row.snap)
	return e, row.version, err
}

func (r fakeExecs) Get(_ context.Context, id kernel.ExecID) (*domain.Execution, Version, error) {
	return r.row(id)
}

// Lock is Get: the fake runs one Tx at a time.
func (r fakeExecs) Lock(ctx context.Context, id kernel.ExecID) (*domain.Execution, Version, error) {
	return r.Get(ctx, id)
}

func (r fakeExecs) ByWorkItem(_ context.Context, item workdomain.ItemID) (*domain.Execution, Version, error) {
	for id, row := range r.u.st.execs {
		if row.snap.Work == item {
			return r.row(id)
		}
	}
	return nil, 0, ErrNotFound
}

func (r fakeExecs) Create(_ context.Context, e *domain.Execution, _ domain.ExecutionStarted) error {
	if _, ok := r.u.st.execs[e.ID()]; ok {
		return ErrExists
	}
	r.u.st.execs[e.ID()] = execRow{snap: e.Snapshot(), version: 1}
	return nil
}

func (r fakeExecs) Save(_ context.Context, e *domain.Execution, ifVersion Version, evs ...domain.Event) error {
	row, ok := r.u.st.execs[e.ID()]
	if !ok {
		return ErrNotFound
	}
	if row.version != ifVersion {
		return ErrConflict
	}
	if r.u.onSave != nil {
		r.u.onSave(e.ID())
	}
	row.snap, row.version = e.Snapshot(), row.version+1
	r.u.st.execs[e.ID()] = row
	for _, ev := range evs {
		if f, ok := ev.(domain.ExecutionEnded); ok {
			r.u.st.facts = append(r.u.st.facts, f)
		}
	}
	return nil
}

func (r fakeExecs) SetHandle(_ context.Context, id kernel.ExecID, h []byte) error {
	row, ok := r.u.st.execs[id]
	if !ok {
		return ErrNotFound
	}
	row.handle = append([]byte(nil), h...)
	r.u.st.execs[id] = row
	return nil
}

func (r fakeExecs) Settlement(_ context.Context, id kernel.ExecID) (Settlement, error) {
	e, _, err := r.row(id)
	if err != nil {
		return Settlement{}, err
	}
	st := Settlement{
		Result: e.Result(), Delivery: e.Delivery(),
		Delivered: e.State() == domain.StateDelivered, Handle: r.u.st.execs[id].handle,
	}
	if e.IsEnded() {
		st.Ended = &domain.ExecutionEnded{
			ExecID: id, Parent: e.Parent(), Root: e.Root(),
			Outcome: e.Outcome(), Delivery: e.Delivery(), EndedAt: e.EndedAt(),
		}
	}
	return st, nil
}

func (r fakeExecs) Children(_ context.Context, parent kernel.ExecID) ([]*domain.Execution, error) {
	var out []*domain.Execution
	for id, row := range r.u.st.execs {
		if row.snap.Parent == parent {
			e, _, err := r.row(id)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
	}
	return out, nil
}

func (r fakeExecs) Descendants(ctx context.Context, root kernel.ExecID) ([]domain.EdgeRow, error) {
	var out []domain.EdgeRow
	queue := []kernel.ExecID{root}
	for len(queue) > 0 {
		kids, err := r.Children(ctx, queue[0])
		if err != nil {
			return nil, err
		}
		queue = queue[1:]
		for _, k := range kids {
			out = append(out, k.Edge())
			queue = append(queue, k.ID())
		}
	}
	return out, nil
}

// ForegroundTree walks foreground edges breadth-first, which is parents
// before children by depth.
func (r fakeExecs) ForegroundTree(ctx context.Context, root kernel.ExecID) ([]TreeNode, error) {
	var out []TreeNode
	queue := []kernel.ExecID{root}
	for len(queue) > 0 {
		kids, err := r.Children(ctx, queue[0])
		if err != nil {
			return nil, err
		}
		queue = queue[1:]
		for _, k := range kids {
			if k.Delivery() != domain.Foreground {
				continue
			}
			_, v, err := r.row(k.ID())
			if err != nil {
				return nil, err
			}
			out = append(out, TreeNode{Exec: k, Version: v})
			queue = append(queue, k.ID())
		}
	}
	return out, nil
}

// LockRoots locks nothing: the fake runs one Tx at a time.
func (fakeExecs) LockRoots(context.Context, []kernel.ExecID) error { return nil }

func (r fakeExecs) Stopping(_ context.Context, ids []kernel.ExecID) (map[kernel.ExecID]domain.CancelReason, error) {
	out := map[kernel.ExecID]domain.CancelReason{}
	for _, id := range ids {
		if row, ok := r.u.st.execs[id]; ok && row.snap.State == domain.StateStopping {
			out[id] = row.snap.CancelReason
		}
	}
	return out, nil
}

func (r fakeExecs) ByIDs(ctx context.Context, ids []kernel.ExecID) ([]*domain.Execution, error) {
	ids = slices.Sorted(slices.Values(ids))
	var out []*domain.Execution
	for _, id := range slices.Compact(ids) {
		e, _, err := r.Get(ctx, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func (r fakeExecs) LiveQuestions(context.Context) ([]kernel.ExecID, error) {
	var out []kernel.ExecID
	for id, row := range r.u.st.execs {
		if row.snap.Kind == domain.KindQuestion && (row.snap.State == domain.StateLive || row.snap.State == domain.StateStopping) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (r fakeExecs) LiveBranchRuns(_ context.Context, owner kernel.OwnerID, bs []kernel.BranchID) ([]kernel.ExecID, error) {
	if len(bs) == 0 {
		return nil, nil
	}
	wantBranch := make(map[kernel.BranchID]bool, len(bs))
	for _, b := range bs {
		wantBranch[b] = true
	}
	seen := map[kernel.ExecID]bool{}
	var out []kernel.ExecID
	for id, row := range r.u.st.execs {
		if row.snap.Placement.Owner != owner || (row.snap.State != domain.StateLive && row.snap.State != domain.StateStopping) {
			continue
		}
		for cur := id; cur != "" && !seen[cur]; {
			seen[cur] = true
			cr, ok := r.u.st.execs[cur]
			if !ok {
				break
			}
			if cr.snap.Kind == domain.KindRun && wantBranch[cr.snap.Placement.Branch] {
				out = append(out, cur)
			}
			cur = cr.snap.Parent
		}
	}
	slices.Sort(out)
	return out, nil
}

type fakeStops struct{ u *fakeUnit }

func (r fakeStops) Record(_ context.Context, owner kernel.OwnerID, id kernel.ExecID, reason domain.CancelReason) (bool, error) {
	if _, ok := r.u.st.execs[id]; ok {
		return true, nil
	}
	k := stopKey{owner, id}
	if _, ok := r.u.st.stops[k]; !ok {
		r.u.st.stops[k] = domain.EarlyStop{Owner: owner, ExecID: id, Reason: reason}
	}
	return false, nil
}

func (r fakeStops) ClaimStart(_ context.Context, owner kernel.OwnerID, id kernel.ExecID) (*domain.EarlyStop, bool, error) {
	s, ok := r.u.st.stops[stopKey{owner, id}]
	if !ok {
		return nil, true, nil
	}
	return &s, false, nil
}
