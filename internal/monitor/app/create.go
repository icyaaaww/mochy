package app

import (
	"context"
	"errors"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// CreateInput is one Monitor tool call: who calls from which branch and
// tree, the call's id, the run's lease its writes are fenced by, the
// call's world and the tool's arguments.
type CreateInput struct {
	Owner   kernel.OwnerID
	Branch  kernel.BranchID
	Tree    kernel.TreeID
	Exec    kernel.ExecID
	Lease   kernel.LeaseRef
	World   execenv.World
	Request domain.Request
}

// Create admits a monitor and enqueues its first tick in one Tx. A replay
// of the same call returns the monitor it created, whatever the arguments
// and even when the conversation is full; it is looked up before the
// world is resolved, so a replay never opens or makes a world again. A
// command's world is resolved as the call's first operation would open it
// and is kept, so later ticks run there whatever the branch focuses then.
// A refused request is domain.ErrRejected; a command without a world is
// toolsdomain.ErrNeedsWorld; the world's own errors are returned as they
// are.
func (s *Service) Create(ctx context.Context, in CreateInput) (domain.Monitor, error) {
	var prev domain.Monitor
	err := s.read(ctx, func(r Reads) (err error) {
		prev, err = r.ByExec(in.Exec)
		return err
	})
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return prev, err
	}
	root, rootTree, err := s.d.Roots.Root(ctx, in.Branch, in.Tree)
	if err != nil {
		return domain.Monitor{}, err
	}
	o := domain.Origin{Owner: in.Owner, Branch: in.Branch, Tree: in.Tree, RootBranch: root, RootTree: rootTree, Exec: in.Exec}
	if o.Zone, o.ZoneDefaulted, err = s.zone(ctx, in.Owner, in.Request); err != nil {
		return domain.Monitor{}, err
	}
	m, err := domain.Admit(in.Request, o, s.d.Clock.Now())
	if err != nil {
		return domain.Monitor{}, err
	}
	if m.HasCommand() {
		if in.World == nil {
			return domain.Monitor{}, toolsdomain.ErrNeedsWorld
		}
		t, err := envapp.ResolveCallTarget(ctx, in.World)
		if err != nil {
			return domain.Monitor{}, err
		}
		m.World, m.Machine, m.WorldKey, m.WorldID, m.ContainerHandle = t.Ref, t.Machine, t.WorldKey, t.WorldID, t.Ref.Handle
	}
	var out domain.Monitor
	err = s.inTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) (err error) {
		out = domain.Monitor{}
		out, err = s.insertIn(ctx, tx, l, m)
		return err
	}, store.Fenced(in.Lease))
	if err != nil {
		return domain.Monitor{}, err
	}
	return out, nil
}

// insertIn writes m and its first tick in l's Tx under the lock of the
// user's conversation, so creators in it, a sub-agent's included, count
// one after another: the tree is locked before any branch row, in the
// order a delete takes. A replay that committed meanwhile is returned as
// stored: the lookup is under the same lock, so it is the one replay guard,
// and the unique create_exec only backs it.
func (s *Service) insertIn(ctx context.Context, tx store.Tx, l *actapp.Listing, m domain.Monitor) (domain.Monitor, error) {
	if err := s.d.Conv.Bind(tx, convapp.Listed{List: l, Clock: s.d.Clock}).Trees().LockOf(ctx, m.RootBranch); err != nil {
		return domain.Monitor{}, err
	}
	repo := s.d.Bind(tx)
	prev, err := repo.ByExec(m.CreateExec)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return prev, err
	}
	active, err := repo.CountActive(m.Owner, m.RootTree)
	if err != nil {
		return domain.Monitor{}, err
	}
	if err := domain.AdmitActive(active); err != nil {
		return domain.Monitor{}, err
	}
	if err := repo.Insert(m); err != nil {
		return domain.Monitor{}, err
	}
	if _, _, err := s.d.Work.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: m.Source().WorkKind(),
		Key: workdomain.DedupeKey(domain.WorkKey(m.ID)), Payload: []byte(m.ID), Due: m.NextAt}); err != nil {
		return domain.Monitor{}, err
	}
	if err := s.acquireHoldIn(tx, m); err != nil {
		return domain.Monitor{}, err
	}
	l.Add(actdomain.TaskChanged{Branch: m.RootBranch})
	return m, nil
}

// List is the monitors r reaches: the active ones, oldest first, then
// those that ended in the last ListEndedWithin, newest first, at most
// ListEndedMax of them.
func (s *Service) List(ctx context.Context, r domain.Reach) ([]domain.Monitor, error) {
	since := s.now().Add(-domain.ListEndedWithin)
	var out []domain.Monitor
	err := s.read(ctx, func(repo Reads) (err error) {
		out, err = repo.List(r, since, domain.ListEndedMax)
		return err
	})
	return out, err
}

// Stop cancels the monitor id within r and returns it as it is after; one
// that had ended is returned with its own end and nothing else moves. It
// writes the row first, then the work item, the order a tick's commit
// takes, so the two queue on the row on PG and the first to commit wins:
// a stop that wins keeps the tick from delivering. An item that never
// started is voided; one that has is woken, so its next claim closes the
// monitor and lets go of its process. A monitor outside r is
// store.ErrNotFound.
func (s *Service) Stop(ctx context.Context, r domain.Reach, id domain.ID) (domain.Monitor, error) {
	now := s.now()
	var out domain.Monitor
	err := s.inTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		out = domain.Monitor{}
		m, stopped, err := s.d.Bind(tx).Stop(id, r, now)
		if err != nil || !stopped {
			out = m
			return err
		}
		ref := workRef(m)
		err = s.d.Work.VoidTx(ctx, tx, ref)
		voided := err == nil
		if errors.Is(err, workdomain.ErrNotVoidable) {
			err = s.d.Work.WakeTx(ctx, tx, ref, now)
		}
		if err != nil {
			return err
		}
		// Clock monitors and voided (never-started) stream monitors release
		// their sandbox hold immediately; running streams keep monitor_stream
		// until closeStream completes process stop so the world stays awake
		// through kill and then becomes sleepable for the 24h retention window.
		if m.Source() != domain.SourceStream || voided {
			if err := s.releaseHoldIn(tx, m); err != nil {
				return err
			}
		}
		l.Add(actdomain.TaskChanged{Branch: m.RootBranch})
		out = m
		return nil
	})
	if err != nil {
		return domain.Monitor{}, err
	}
	return out, nil
}
