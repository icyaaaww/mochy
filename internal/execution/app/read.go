package app

import (
	"context"
	"iter"
	"slices"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// GetStatus shows one execution to its owner; anyone else gets ErrNotFound.
func (s *Service) GetStatus(ctx context.Context, p kernel.Principal, id kernel.ExecID) (v StatusView, err error) {
	err = s.do(ctx, func(u Unit) error {
		e, _, err := s.getVisible(ctx, u, p.Owner, id)
		if err == nil {
			v = statusOf(e)
		}
		return err
	})
	return v, err
}

// Lineage lists root's edge and its descendants' edges visible to the
// caller; rows of another owner are left out as if absent.
func (s *Service) Lineage(ctx context.Context, p kernel.Principal, root kernel.ExecID) (rows []domain.EdgeRow, err error) {
	err = s.do(ctx, func(u Unit) error {
		e, _, err := s.getVisible(ctx, u, p.Owner, root)
		if err != nil {
			return err
		}
		desc, err := u.Executions().Descendants(ctx, root)
		if err != nil {
			return err
		}
		rows = append(rows[:0], e.Edge())
		for _, r := range desc {
			if r.Owner == p.Owner {
				rows = append(rows, r)
			}
		}
		return nil
	})
	return rows, err
}

// Await yields each of ids once it has ended, in the order they end, and
// stops after the last or on the first error.
func (s *Service) Await(ctx context.Context, ids []kernel.ExecID) iter.Seq2[*domain.Execution, error] {
	return func(yield func(*domain.Execution, error) bool) {
		keys := make([]string, len(ids))
		for i, id := range ids {
			keys[i] = ExecTopic(id)
		}
		wake, cancel := s.d.Tail.Subscribe(ctx, keys...)
		defer cancel()
		left := append([]kernel.ExecID(nil), ids...)
		for len(left) > 0 {
			var ended []*domain.Execution
			err := s.do(ctx, func(u Unit) error {
				ended = ended[:0]
				for _, id := range left {
					e, _, err := u.Executions().Get(ctx, id)
					if err != nil {
						return err
					}
					if e.IsEnded() {
						ended = append(ended, e)
					}
				}
				return nil
			})
			if err != nil {
				yield(nil, err)
				return
			}
			for _, e := range ended {
				if !yield(e, nil) {
					return
				}
				left = without(left, e.ID())
			}
			if len(left) > 0 && !s.sleep(ctx, wake) {
				yield(nil, ctx.Err())
				return
			}
		}
	}
}

// Delegation is a child run its parent waits for: delivered in the
// foreground and not ended. Call is the parent's tool call that delegated
// it.
type Delegation struct {
	Exec kernel.ExecID
	Call string
}

// Delegations yields, to parent's owner only (ErrNotFound otherwise), the
// delegations parent waits for each time that set changes, the first set
// included, and the empty set once parent has ended; then it stops. A
// child's start saves parent, so it wakes parent's topic; its move to the
// background and its end wake its own. Nothing polls.
func (s *Service) Delegations(ctx context.Context, p kernel.Principal, parent kernel.ExecID) iter.Seq2[[]Delegation, error] {
	return s.ForegroundCalls(ctx, p, parent, nil)
}

// ForegroundCalls is Delegations with, beside the child runs, the
// foreground tool executions of parent whose tool is one of tools, ended
// or not: the calls whose own stream a reader of parent reads while
// parent waits, a call that ended at once included.
func (s *Service) ForegroundCalls(ctx context.Context, p kernel.Principal, parent kernel.ExecID, tools []string) iter.Seq2[[]Delegation, error] {
	return func(yield func([]Delegation, error) bool) {
		if _, err := s.GetStatus(ctx, p, parent); err != nil {
			yield(nil, err)
			return
		}
		keys := delegationKeys(parent, nil)
		wake, cancel := s.d.Tail.Subscribe(ctx, keys...)
		defer func() { cancel() }()
		var last []Delegation
		for first := true; ; {
			// Every read follows the subscription to what it read; a set
			// that names other children subscribes to them and reads again.
			ds, ended, err := s.delegations(ctx, parent, tools)
			if err != nil {
				yield(nil, err)
				return
			}
			if k := delegationKeys(parent, ds); !slices.Equal(k, keys) {
				cancel()
				keys = k
				wake, cancel = s.d.Tail.Subscribe(ctx, keys...)
				continue
			}
			if first || !slices.Equal(ds, last) {
				if !yield(ds, nil) {
					return
				}
				first, last = false, ds
			}
			if ended || !s.sleep(ctx, wake) {
				return
			}
		}
	}
}

// delegations reads the delegations parent waits for, and its foreground
// executions of tools; ended reports that parent has ended, which leaves
// none.
func (s *Service) delegations(ctx context.Context, parent kernel.ExecID, tools []string) (ds []Delegation, ended bool, err error) {
	err = s.do(ctx, func(u Unit) error {
		e, _, err := u.Executions().Get(ctx, parent)
		if err != nil || e.IsEnded() {
			ended = err == nil
			return err
		}
		cs, err := u.Executions().Children(ctx, parent)
		ds = ds[:0]
		for _, c := range cs {
			if waitedFor(c, tools) {
				ds = append(ds, Delegation{Exec: c.ID(), Call: c.Label().Call})
			}
		}
		return err
	})
	return ds, ended, err
}

// waitedFor reports a child its parent waits for in the foreground: a run
// not ended, or an execution of one of tools.
func waitedFor(c *domain.Execution, tools []string) bool {
	if c.Delivery() != domain.Foreground {
		return false
	}
	if c.Kind() == domain.KindRun {
		return !c.IsEnded()
	}
	return c.Kind() == domain.KindTool && slices.Contains(tools, c.Label().Tool)
}

func delegationKeys(parent kernel.ExecID, ds []Delegation) []string {
	keys := []string{ExecTopic(parent)}
	for _, d := range ds {
		keys = append(keys, ExecTopic(d.Exec))
	}
	return keys
}

func without(ids []kernel.ExecID, id kernel.ExecID) []kernel.ExecID {
	out := ids[:0]
	for _, x := range ids {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}
