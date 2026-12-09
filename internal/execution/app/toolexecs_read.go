package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ToolScope bounds a model's look at, read of or stop of a background task
// to the conversation its call runs in: the tree of RunExec, the calling
// run, for Owner (old background_stdin.go, scoped by tree). Any other
// execution is ErrTaskNotFound.
type ToolScope struct {
	Owner   kernel.OwnerID
	RunExec kernel.ExecID
}

// Session is a background task as a model's tool sees it: its view, the
// opaque handle its background continuation keeps, and how far the model
// has read it.
type Session struct {
	View   TaskView
	Handle []byte
	Read   domain.Read
	Ended  bool
}

func sessionOf(t Task, handle []byte) Session {
	return Session{View: t.View(), Handle: handle, Read: t.Exec.Read(), Ended: t.Exec.IsEnded()}
}

// treeOf is the tree of the scope's run.
func (t ToolExecs) treeOf(ctx context.Context, sc ToolScope) (tree kernel.TreeID, err error) {
	err = t.s.do(ctx, func(u Unit) error {
		r, err := u.Runs().Get(ctx, sc.RunExec)
		if r != nil {
			tree = r.Tree
		}
		return err
	})
	return tree, err
}

// listedIn accepts the tasks of the scope's tree.
func (t ToolExecs) listedIn(ctx context.Context, sc ToolScope) (func(Task) bool, error) {
	tree, err := t.treeOf(ctx, sc)
	if err != nil {
		return nil, err
	}
	return func(task Task) bool { return t.s.taskListed(task, sc.Owner, tree) }, nil
}

// Session looks up a task of the scope's tree; ErrTaskNotFound for
// anything else, a storage failure as itself.
func (t ToolExecs) Session(ctx context.Context, sc ToolScope, id kernel.ExecID) (Session, error) {
	listed, err := t.listedIn(ctx, sc)
	if err != nil {
		return Session{}, err
	}
	var out Session
	err = t.s.do(ctx, func(u Unit) error {
		task, err := u.Runs().Task(ctx, id)
		if errors.Is(err, ErrNotFound) || err == nil && !listed(task) {
			return fmt.Errorf("%w: %s", ErrTaskNotFound, id)
		}
		if err != nil {
			return err
		}
		st, err := u.Executions().Settlement(ctx, id)
		out = sessionOf(task, st.Handle)
		return err
	})
	return out, err
}

// Running lists the running tasks of the scope's tree that run tool,
// oldest first, with their handles.
func (t ToolExecs) Running(ctx context.Context, sc ToolScope, tool string) ([]Session, error) {
	tree, err := t.treeOf(ctx, sc)
	if err != nil {
		return nil, err
	}
	var out []Session
	err = t.s.do(ctx, func(u Unit) error {
		ts, err := u.Runs().Tasks(ctx, sc.Owner, tree)
		if err != nil {
			return err
		}
		out = out[:0]
		for _, task := range ts {
			if task.Exec.IsEnded() || task.Exec.Label().Tool != tool {
				continue
			}
			st, err := u.Executions().Settlement(ctx, task.Exec.ID())
			if err != nil {
				return err
			}
			out = append(out, sessionOf(task, st.Handle))
		}
		return nil
	})
	return out, err
}

// BeginRead marks reader as reading session id of the scope's tree, under
// its root's lock as every write of it is, and returns the session: the
// command's end then waits for the read's result (WaitRead). An ended
// session takes no mark and is returned as it is.
func (t ToolExecs) BeginRead(ctx context.Context, sc ToolScope, id, reader kernel.ExecID) (Session, error) {
	listed, err := t.listedIn(ctx, sc)
	if err != nil {
		return Session{}, err
	}
	var out Session
	err = t.s.do(ctx, func(u Unit) error {
		if err := u.Executions().LockRoots(ctx, []kernel.ExecID{id}); err != nil {
			return err
		}
		task, err := u.Runs().Task(ctx, id)
		if errors.Is(err, ErrNotFound) || err == nil && !listed(task) {
			return fmt.Errorf("%w: %s", ErrTaskNotFound, id)
		}
		if err != nil {
			return err
		}
		st, err := u.Executions().Settlement(ctx, id)
		if err != nil {
			return err
		}
		if !task.Exec.IsEnded() && task.Exec.Kind() == domain.KindTool {
			e, v, err := u.Executions().Get(ctx, id)
			if err != nil {
				return err
			}
			if err := e.BeginRead(reader); err != nil {
				return err
			}
			if err := u.Executions().Save(ctx, e, v); err != nil {
				return err
			}
			task.Exec = e
		}
		out = sessionOf(task, st.Handle)
		return nil
	})
	return out, err
}

// RecordReadIn commits, in u, reader's read of session's command up to
// offset, with its exit when exit: the read's result commits in the same
// Tx, so the model has read exactly what the next read skips. A session
// that ended meanwhile is left as it is.
func (s *Service) RecordReadIn(ctx context.Context, u Unit, session, reader kernel.ExecID, offset int64, exit bool) error {
	if err := u.Executions().LockRoots(ctx, []kernel.ExecID{session}); err != nil {
		return err
	}
	e, v, err := u.Executions().Get(ctx, session)
	if err != nil || !e.RecordRead(reader, offset, exit) {
		return err
	}
	return u.Executions().Save(ctx, e, v)
}

// readWait bounds how long a command's end waits for a read in flight to
// commit: a write's longest yield and its commit. A reader that never
// commits (its process died) only delays the end by it.
const readWait = 40 * time.Second

// ReadState is how far the model has read the command an execution runs,
// and when the execution started.
type ReadState struct {
	domain.Read
	StartedAt time.Time
}

// WaitRead returns how far the model has read exec's command once no read
// of it is in flight: its reader ended, or committed, or readWait passed.
// A read commits on exec's row and a reader ends on its own, so both
// topics wake it.
func (t ToolExecs) WaitRead(ctx context.Context, exec kernel.ExecID) (ReadState, error) {
	wake, cancel := t.s.d.Tail.Subscribe(ctx, ExecTopic(exec))
	defer cancel()
	wctx, done := context.WithTimeout(ctx, readWait)
	defer done()
	var watched kernel.ExecID
	var ended <-chan struct{}
	for {
		r, busy, err := t.read(ctx, exec)
		if err != nil || !busy {
			return r, err
		}
		if r.Reader != watched {
			c, stop := t.s.d.Tail.Subscribe(ctx, ExecTopic(r.Reader))
			defer stop()
			watched, ended = r.Reader, c
			continue // read again: the reader may have ended before the subscription
		}
		select {
		case <-wake:
		case <-ended:
		case <-wctx.Done():
			if ctx.Err() != nil {
				return ReadState{}, ctx.Err()
			}
			return r, nil
		}
	}
}

// ReadOf returns how far the model has read exec's command and whether a
// read of it is in flight.
func (t ToolExecs) ReadOf(ctx context.Context, exec kernel.ExecID) (ReadState, bool, error) {
	return t.read(ctx, exec)
}

func (t ToolExecs) read(ctx context.Context, exec kernel.ExecID) (r ReadState, busy bool, err error) {
	err = t.s.do(ctx, func(u Unit) error {
		e, _, err := u.Executions().Get(ctx, exec)
		if err != nil {
			return err
		}
		r = ReadState{Read: e.Read(), StartedAt: e.StartedAt()}
		if r.Reader == "" {
			return nil
		}
		reader, _, err := u.Executions().Get(ctx, r.Reader)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		busy = err == nil && !reader.IsEnded()
		return err
	})
	return r, busy, err
}

// TaskStopped is a task a model's stop left: its view and, once it has
// ended, its result text. Stopped is set when the task was still running
// when the stop came, so the result is the stop's.
type TaskStopped struct {
	View    TaskView
	Result  string
	Stopped bool
}

// StopTask stops a task of the scope's tree as StopTask does for a tree.
// Anything else is ErrTaskNotFound.
//
// A tool call's stop is the model's (ModelStop): when it ends within the
// wait, the result shows that end, and the end notifies nothing more.
// When it does not, the stop becomes the user's again so the end notifies.
// A delegated run's result is its report, which the stop does not show:
// its stop stays the user's.
func (t ToolExecs) StopTask(ctx context.Context, sc ToolScope, id kernel.ExecID) (TaskStopped, error) {
	listed, err := t.listedIn(ctx, sc)
	if err != nil {
		return TaskStopped{}, err
	}
	pre, err := t.s.task(ctx, id, listed)
	if err != nil {
		return TaskStopped{}, err
	}
	r := domain.ModelStop
	if pre.Exec.Kind() == domain.KindRun {
		r = domain.UserStop
	}
	task, view, err := t.s.stopTask(ctx, sc.Owner, id, r, listed)
	if err == nil && !task.Exec.IsEnded() && r == domain.ModelStop {
		task, err = t.s.keepNotice(ctx, id, listed)
		if err == nil {
			view = task.View()
		}
	}
	if err != nil {
		return TaskStopped{}, err
	}
	out := TaskStopped{View: view, Stopped: !pre.Exec.IsEnded()}
	if task.Exec.IsEnded() {
		out.Result = string(task.Exec.Result().Inline)
	}
	return out, nil
}

// keepNotice makes id's stop, which the wait did not see end, an ordinary
// stop, under its root's lock as every stop write is, and returns the task
// as it is then. An end that committed first already stands: the version
// CAS loses and the retry reads it, ended, which the caller then shows.
func (s *Service) keepNotice(ctx context.Context, id kernel.ExecID, listed func(Task) bool) (Task, error) {
	err := s.do(ctx, func(u Unit) error {
		if err := u.Executions().LockRoots(ctx, []kernel.ExecID{id}); err != nil {
			return err
		}
		e, v, err := u.Executions().Get(ctx, id)
		if err != nil || !e.KeepNotice() {
			return err
		}
		return u.Executions().Save(ctx, e, v)
	})
	if err != nil {
		return Task{}, err
	}
	return s.task(ctx, id, listed)
}
