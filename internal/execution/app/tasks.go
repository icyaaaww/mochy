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
}

// TaskRunning is the status of a task that has not ended.
const TaskRunning = "running"

// Task is a task view row: the execution and the tree of its run.
type Task struct {
	Exec *domain.Execution
	Tree kernel.TreeID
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

// Tasks lists the task view of tree for p, oldest first: every execution
// of its runs that went to the background, ended ones included.
func (s *Service) Tasks(ctx context.Context, p kernel.Principal, tree kernel.TreeID) (out []TaskView, err error) {
	err = s.do(ctx, func(u Unit) error {
		ts, err := u.Runs().Tasks(ctx, p.Owner, tree)
		out = out[:0]
		for _, t := range ts {
			out = append(out, t.View())
		}
		return err
	})
	return out, err
}

// Task is one task of tree for p; anything else, a foreground execution
// included, is ErrTaskNotFound.
func (s *Service) Task(ctx context.Context, p kernel.Principal, tree kernel.TreeID, id kernel.ExecID) (TaskView, error) {
	t, err := s.task(ctx, id, func(t Task) bool { return t.listed(p.Owner, tree) })
	if err != nil {
		return TaskView{}, err
	}
	return t.View(), nil
}

func (t Task) listed(o kernel.OwnerID, tree kernel.TreeID) bool {
	return t.Exec.Placement().Owner == o && t.Tree == tree && t.Exec.Delivery() == domain.Background
}

// taskStopWait bounds how long a task stop waits for the task to end.
const taskStopWait = 5 * time.Second

// StopTask stops a task of tree for p through the one stop entry, as a
// user stop, waits up to taskStopWait for it to end and returns its view
// then: still running when it has not ended. A repeated stop returns the
// state it finds. The stop is recorded even when the wait runs out.
func (s *Service) StopTask(ctx context.Context, p kernel.Principal, tree kernel.TreeID, id kernel.ExecID) (TaskView, error) {
	t, err := s.stopTask(ctx, p.Owner, id, domain.UserStop, func(t Task) bool { return t.listed(p.Owner, tree) })
	if err != nil {
		return TaskView{}, err
	}
	return t.View(), nil
}

// stopTask cancels id for r when listed accepts its task and waits for its
// end; the task it returns is the last one read.
func (s *Service) stopTask(ctx context.Context, o kernel.OwnerID, id kernel.ExecID, r domain.CancelReason, listed func(Task) bool) (Task, error) {
	wake, cancel := s.d.Tail.Subscribe(ctx, ExecTopic(id))
	defer cancel()
	t, err := s.task(ctx, id, listed)
	if err != nil {
		return Task{}, err
	}
	if _, err := s.Cancel(ctx, CancelCmd{Owner: o, ID: id, Reason: r}); err != nil {
		return Task{}, err
	}
	wctx, done := context.WithTimeout(ctx, taskStopWait)
	defer done()
	for !t.Exec.IsEnded() && s.sleep(wctx, wake) {
		if t, err = s.task(ctx, id, listed); err != nil {
			return Task{}, err
		}
	}
	return s.task(ctx, id, listed)
}

// task reads id's task, ErrTaskNotFound unless listed accepts it.
func (s *Service) task(ctx context.Context, id kernel.ExecID, listed func(Task) bool) (t Task, err error) {
	err = s.do(ctx, func(u Unit) error {
		t, err = u.Runs().Task(ctx, id)
		if errors.Is(err, ErrNotFound) || err == nil && !listed(t) {
			return fmt.Errorf("%w: %s", ErrTaskNotFound, id)
		}
		return err
	})
	return t, err
}
