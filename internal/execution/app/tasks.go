package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ErrTaskNotFound: the id names no execution of the task view, which holds
// only the executions that went to the background. The text is the one
// the model and the client read.
var ErrTaskNotFound = errors.New("background task not found")

// TaskView is one background task as the model and the client see it. Its
// keys are fixed; internal fields (attempt, delivery, parent, owner) are
// never shown. Session is the branch the task runs on, Run the run that
// started it.
type TaskView struct {
	ID            kernel.ExecID   `json:"id"`
	Session       kernel.BranchID `json:"session_id"`
	Call          string          `json:"call_id"`
	Run           kernel.ExecID   `json:"run_id"`
	Tool          string          `json:"tool"`
	Status        string          `json:"status"`
	FailureReason string          `json:"failure_reason,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	StartedAt     time.Time       `json:"started_at"`
	FinishedAt    *time.Time      `json:"finished_at,omitempty"`
	// CancelRequestedAt is when a stop was recorded: a task still running
	// shows as stopping.
	CancelRequestedAt *time.Time `json:"cancel_requested_at,omitempty"`
	// Rounds is a sub-agent task's model rounds ended so far.
	Rounds int `json:"rounds,omitempty"`
}

// TaskRunning is the status of a task that has not ended.
const TaskRunning = "running"

// Task is a task view row: the execution, the tree of its run, and the parent
// run's kind and opaque config snapshot for visibility filtering.
type Task struct {
	Exec         *domain.Execution
	Tree         kernel.TreeID
	ParentKind   string
	ParentConfig []byte
}

// View is t as the client sees it. A task's row is created and started in
// one Tx, so created_at and started_at are the same instant.
func (t Task) View() TaskView {
	e := t.Exec
	v := TaskView{ID: e.ID(), Session: e.Placement().Branch, Call: e.Label().Call, Run: e.Parent(), Tool: e.Label().Tool,
		Status: TaskRunning, CreatedAt: e.StartedAt(), StartedAt: e.StartedAt()}
	if e.IsEnded() {
		at := e.EndedAt()
		v.Status, v.FinishedAt = string(e.Outcome().Status), &at
		if e.Outcome().Status == domain.Failed {
			v.FailureReason = e.Outcome().Reason
		}
	}
	if at := e.CancelRequestedAt(); !at.IsZero() {
		v.CancelRequestedAt = &at
	}
	return v
}

// TaskAgent identifies a sub-agent even when its tree is outside the
// sidebar. Active is the execution occupying its branch, not the client
// key used in activity events.
type TaskAgent struct {
	Parent       kernel.BranchID `json:"parent_session_id"`
	ParentRun    kernel.ExecID   `json:"parent_run_id"`
	Session      kernel.BranchID `json:"session_id"`
	Call         string          `json:"call_id"`
	StartedAt    time.Time       `json:"started_at"`
	Active       kernel.ExecID   `json:"active_id,omitempty"`
	ParentKind   string          `json:"-"`
	ParentConfig []byte          `json:"-"`
}

type TaskList struct {
	Tasks  []TaskView  `json:"tasks"`
	Agents []TaskAgent `json:"agents,omitempty"`
}

// Tasks lists the task view of tree for p, oldest first: every execution
// of its runs that went to the background, ended ones included. It only
// reads, so it reads in a snapshot and never holds the writer.
func (s *Service) Tasks(ctx context.Context, p kernel.Principal, tree kernel.TreeID) ([]TaskView, error) {
	list, err := s.TaskPanel(ctx, p, tree, false)
	return list.Tasks, err
}

// TaskPanel reads background tasks and their sibling foreground agents
// in one snapshot, so an old task cannot stand for a newer run.
func (s *Service) TaskPanel(ctx context.Context, p kernel.Principal, tree kernel.TreeID, withAgents bool) (out TaskList, err error) {
	err = s.d.Runs.ReadTasks(ctx, p.Owner, tree, withAgents, func(ts []Task, agents []TaskAgent, log StreamReads) error {
		out = TaskList{Tasks: make([]TaskView, 0, len(ts))}
		for _, a := range agents {
			if !s.isHiddenRun(a.ParentKind, a.ParentConfig) {
				out.Agents = append(out.Agents, a)
			}
		}
		for _, t := range ts {
			if s.isHiddenRun(t.ParentKind, t.ParentConfig) {
				continue
			}
			v, err := s.viewOf(ctx, log, t)
			if err != nil {
				return err
			}
			out.Tasks = append(out.Tasks, v)
		}
		return nil
	})
	return out, err
}

// Task is one task of tree for p; anything else, a foreground execution
// included, is ErrTaskNotFound.
func (s *Service) Task(ctx context.Context, p kernel.Principal, tree kernel.TreeID, id kernel.ExecID) (TaskView, error) {
	_, v, err := s.taskView(ctx, id, func(t Task) bool { return s.taskListed(t, p.Owner, tree) })
	return v, err
}

func (s *Service) taskListed(t Task, o kernel.OwnerID, tree kernel.TreeID) bool {
	return t.Exec.Placement().Owner == o && t.Tree == tree && t.Exec.Delivery() == domain.Background && !s.isHiddenRun(t.ParentKind, t.ParentConfig)
}

// taskStopWait bounds how long a task stop waits for the task to end.
const taskStopWait = 5 * time.Second

// StopTask stops a task of tree for p through the one stop entry, as a
// user stop, waits up to taskStopWait for it to end and returns its view
// then: still running when it has not ended. A repeated stop returns the
// state it finds. The stop is recorded even when the wait runs out.
func (s *Service) StopTask(ctx context.Context, p kernel.Principal, tree kernel.TreeID, id kernel.ExecID) (TaskView, error) {
	_, v, err := s.stopTask(ctx, p.Owner, id, domain.UserStop, func(t Task) bool { return s.taskListed(t, p.Owner, tree) })
	return v, err
}

// stopTask cancels id for r when listed accepts its task and waits for its
// end; the task and view it returns are read together in one final transaction.
func (s *Service) stopTask(ctx context.Context, o kernel.OwnerID, id kernel.ExecID, r domain.CancelReason, listed func(Task) bool) (Task, TaskView, error) {
	wake, cancel := s.d.Tail.Subscribe(ctx, ExecTopic(id))
	defer cancel()
	t, err := s.task(ctx, id, listed)
	if err != nil {
		return Task{}, TaskView{}, err
	}
	if _, err := s.Cancel(ctx, CancelCmd{Owner: o, ID: id, Reason: r}); err != nil {
		return Task{}, TaskView{}, err
	}
	wctx, done := context.WithTimeout(ctx, taskStopWait)
	defer done()
	for !t.Exec.IsEnded() && s.sleep(wctx, wake) {
		if t, err = s.task(ctx, id, listed); err != nil {
			return Task{}, TaskView{}, err
		}
	}
	return s.taskView(ctx, id, listed)
}

// task reads id's task, ErrTaskNotFound unless listed accepts it.
func (s *Service) task(ctx context.Context, id kernel.ExecID, listed func(Task) bool) (t Task, err error) {
	err = s.do(ctx, func(u Unit) error {
		t = Task{}
		t, err = u.Runs().Task(ctx, id)
		if errors.Is(err, ErrNotFound) || err == nil && !listed(t) {
			return fmt.Errorf("%w: %s", ErrTaskNotFound, id)
		}
		return err
	})
	return t, err
}

// taskView reads id's task and its view (including completed rounds for
// sub-agent runs) in one transaction.
func (s *Service) taskView(ctx context.Context, id kernel.ExecID, listed func(Task) bool) (t Task, v TaskView, err error) {
	err = s.do(ctx, func(u Unit) error {
		t, v = Task{}, TaskView{}
		t, err = u.Runs().Task(ctx, id)
		if errors.Is(err, ErrNotFound) || err == nil && !listed(t) {
			return fmt.Errorf("%w: %s", ErrTaskNotFound, id)
		}
		if err != nil {
			return err
		}
		v, err = s.viewOf(ctx, u.Stream(), t)
		return err
	})
	return t, v, err
}

// viewOf builds the TaskView of t, populating completed model rounds for
// background sub-agent runs from the chunks log has (plus any unflushed
// in-process chunks) without subscribing or waiting.
func (s *Service) viewOf(ctx context.Context, log StreamReads, t Task) (TaskView, error) {
	v := t.View()
	if t.Exec.Kind() != domain.KindRun || log == nil {
		return v, nil
	}
	n, err := s.streamRounds(ctx, log, t.Exec.ID())
	if err != nil {
		return TaskView{}, err
	}
	v.Rounds = n
	return v, nil
}

// streamRounds counts completed model rounds on stream id up to its current
// tail directly from the store (and any unflushed in-process chunks in the
// LiveHub) without subscribing or blocking. A purged/missing stream has 0.
func (s *Service) streamRounds(ctx context.Context, log StreamReads, id kernel.ExecID) (int, error) {
	dh, err := log.Head(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	live := s.hub.After(id, kernel.Cursor{Gen: dh.Gen, Offset: dh.Tail})
	h := dh.Advance(live)
	if h.Tail == 0 {
		return 0, nil
	}
	from := h.RoundStart(h.Tail + 1)
	n := 0
	for cur := from; cur <= dh.Tail; {
		cs, err := log.ReadRange(ctx, id, cur, s.d.ReadBatch)
		if errors.Is(err, ErrNotFound) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if len(cs) == 0 {
			break
		}
		advanced := false
		for _, c := range cs {
			if c.Seq > dh.Tail {
				break
			}
			if c.Seq < cur {
				continue
			}
			n = domain.AdvanceRounds(n, c)
			cur = c.Seq + 1
			advanced = true
		}
		if !advanced {
			break
		}
	}
	for _, c := range live {
		if c.Seq >= from {
			n = domain.AdvanceRounds(n, c)
		}
	}
	return n, nil
}
