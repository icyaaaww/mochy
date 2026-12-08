//go:build darwin || linux

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// sessions is execution as the shell tools see it, in memory: the
// background tasks of one conversation, how far the model has read each
// and the reads in flight. A read commits only through commit, as the
// round's Tx commits a result's Outcome.Read.
type sessions struct {
	mu    sync.Mutex
	tasks map[kernel.ExecID]*task
	order []kernel.ExecID
	// stop, when set, ends a stopped task; nil leaves it running.
	stop  func(ctx context.Context, id kernel.ExecID) (string, error)
	fail  error // every call fails with it
	reads map[kernel.ExecID]execapp.ReadState
	clock kernel.Clock // starts a command not listed yet at Now
}

type task struct {
	view   execapp.TaskView
	handle []byte
	ended  bool
}

func newSessions(clock kernel.Clock) *sessions {
	return &sessions{tasks: map[kernel.ExecID]*task{}, reads: map[kernel.ExecID]execapp.ReadState{}, clock: clock}
}

// add lists o, a call that went to the background, as a running task.
func (s *sessions) add(t *testing.T, inv toolrt.Invocation, o toolrt.Outcome) {
	t.Helper()
	if o.Deferred == nil {
		t.Fatalf("Outcome %+v went not to the background", o)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[inv.Exec] = &task{view: execapp.TaskView{ID: inv.Exec, Session: inv.Branch, Tool: inv.Name, Status: execapp.TaskRunning,
		StartedAt: s.clock.Now()}, handle: o.Deferred.Handle}
	if _, ok := s.reads[inv.Exec]; !ok {
		s.reads[inv.Exec] = execapp.ReadState{StartedAt: s.clock.Now()}
	}
	s.order = append(s.order, inv.Exec)
	if o.Read != nil {
		s.commitLocked(inv.Exec, *o.Read)
	}
}

// end marks id ended with status.
func (s *sessions) end(id kernel.ExecID, status execdomain.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[id].ended, s.tasks[id].view.Status = true, string(status)
}

// commit applies a read the reader's result carried.
func (s *sessions) commit(reader kernel.ExecID, o toolrt.Outcome) {
	if o.Read == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commitLocked(reader, *o.Read)
}

func (s *sessions) commitLocked(reader kernel.ExecID, r tool.ProcessRead) {
	st := s.reads[r.Session]
	st.Offset, st.Exit = max(st.Offset, r.Offset), st.Exit || r.Exit
	if st.Reader == reader {
		st.Reader = ""
	}
	s.reads[r.Session] = st
}

func (s *sessions) read(id kernel.ExecID) execapp.ReadState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.reads[id]
	if !ok {
		st.StartedAt = s.clock.Now()
		s.reads[id] = st
	}
	return st
}

func (s *sessions) session(id kernel.ExecID) execapp.Session {
	t := s.tasks[id]
	return execapp.Session{View: t.view, Handle: t.handle, Read: s.reads[id].Read, Ended: t.ended}
}

func (s *sessions) BeginRead(_ context.Context, _ execapp.ToolScope, id, reader kernel.ExecID) (execapp.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return execapp.Session{}, s.fail
	}
	t, ok := s.tasks[id]
	if !ok {
		return execapp.Session{}, execapp.ErrTaskNotFound
	}
	if !t.ended {
		st := s.reads[id]
		st.Reader = reader
		s.reads[id] = st
	}
	return s.session(id), nil
}

func (s *sessions) Running(_ context.Context, _ execapp.ToolScope, tool string) ([]execapp.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return nil, s.fail
	}
	var out []execapp.Session
	for _, id := range s.order {
		if t := s.tasks[id]; !t.ended && t.view.Tool == tool {
			out = append(out, s.session(id))
		}
	}
	return out, nil
}

func (s *sessions) StopTask(ctx context.Context, _ execapp.ToolScope, id kernel.ExecID) (execapp.TaskStopped, error) {
	s.mu.Lock()
	t, ok := s.tasks[id]
	stop := s.stop
	s.mu.Unlock()
	if !ok {
		// As the service answers: the id follows the sentinel.
		return execapp.TaskStopped{}, fmt.Errorf("%w: %s", execapp.ErrTaskNotFound, id)
	}
	if t.ended {
		return execapp.TaskStopped{View: t.view}, nil
	}
	if stop == nil {
		return execapp.TaskStopped{View: t.view, Stopped: true}, nil
	}
	result, err := stop(ctx, id)
	if err != nil {
		return execapp.TaskStopped{}, err
	}
	s.end(id, execdomain.Cancelled)
	return execapp.TaskStopped{View: s.tasks[id].view, Result: result, Stopped: true}, nil
}

// WaitRead does not wait: no test runs a read across an exit.
func (s *sessions) WaitRead(_ context.Context, exec kernel.ExecID) (execapp.ReadState, error) {
	return s.read(exec), nil
}

func (s *sessions) ReadOf(_ context.Context, exec kernel.ExecID) (execapp.ReadState, bool, error) {
	st := s.read(exec)
	return st, st.Reader != "", nil
}

// fakeNotices is inbox's PendingNotice query in memory for write_stdin ended-session tests.
type fakeNotices struct {
	mu    sync.Mutex
	items map[inboxdomain.ItemID]inboxdomain.Item
	fail  error
}

func newFakeNotices() *fakeNotices {
	return &fakeNotices{items: map[inboxdomain.ItemID]inboxdomain.Item{}}
}

func (n *fakeNotices) add(it inboxdomain.Item) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.items[it.ID()] = it
}

func (n *fakeNotices) Do(_ context.Context, p kernel.Principal, branch kernel.BranchID, key inboxdomain.IdempotencyKey) (inboxdomain.Item, bool, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.fail != nil {
		return inboxdomain.Item{}, false, n.fail
	}
	it, ok := n.items[inboxdomain.ItemIDFor(p.Owner, key)]
	if !ok || !inboxdomain.OwnedBy(it.Owner(), p.Owner) || it.Branch() != branch ||
		it.Kind() != inboxdomain.TaskNotice || it.State() != inboxdomain.StatePending {
		return inboxdomain.Item{}, false, nil
	}
	return it, true, nil
}

var (
	_ app.Sessions = (*sessions)(nil)
	_ app.Reads    = (*sessions)(nil)
	_ app.Notices  = (*fakeNotices)(nil)
)

// shellEnv is an env with the general tools over one sessions fake.
type shellEnv struct {
	*env
	s *sessions
	n *fakeNotices
}

func newShellEnv(t *testing.T, d app.Deps) shellEnv {
	t.Helper()
	if d.Clock == nil {
		d.Clock = wallClock{}
	}
	return newShellEnvTimed(t, d, d.Clock)
}

// newShellEnvTimed is newShellEnv with the shell tools on clock of their
// own; d.Clock still times the catalog's yield and foreground limit.
func newShellEnvTimed(t *testing.T, d app.Deps, tools kernel.Clock) shellEnv {
	t.Helper()
	s := newSessions(tools)
	n := newFakeNotices()
	var worlds app.Worlds
	e := newEnvWith(t, d, app.GeneralTools(app.GeneralDeps{Sessions: s, Reads: s, Notices: n, Worlds: lateWorlds{&worlds}, Clock: tools}))
	worlds = e.prov
	return shellEnv{env: e, s: s, n: n}
}

// lateWorlds opens through the provisioner the env makes after the tools.
type lateWorlds struct{ w *app.Worlds }

func (l lateWorlds) Open(ctx context.Context, ref execenv.Ref) (execenv.World, error) {
	return (*l.w).Open(ctx, ref)
}

func execArgs(cmd string, more ...any) string {
	m := map[string]any{"cmd": cmd}
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i].(string)] = more[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// background runs cmd as exec_command until it yields after yieldMs and
// lists it as a running task.
func (e shellEnv) background(t *testing.T, cmd string, more ...any) (toolrt.Invocation, toolrt.Outcome) {
	t.Helper()
	inv := e.inv(app.ToolExecCommand, execArgs(cmd, more...))
	inv.YieldNow = make(chan struct{})
	o := e.exec(t, inv)
	e.s.add(t, inv, o)
	return inv, o
}

// backgroundAt is background that moves cmd once its output shows seen,
// however long its shell takes to start; the yield is the longest the
// tool takes, so it cannot come first.
func (e shellEnv) backgroundAt(t *testing.T, seen, cmd string, more ...any) (toolrt.Invocation, toolrt.Outcome) {
	t.Helper()
	inv := e.inv(app.ToolExecCommand, execArgs(cmd, append([]any{"yield_time_ms", 30000}, more...)...))
	now := make(chan struct{})
	inv.YieldNow = now
	onOutput(&inv, seen, func() { close(now) })
	o := e.exec(t, inv)
	e.s.add(t, inv, o)
	return inv, o
}

// onOutput runs fn once the output inv streams first contains seen.
func onOutput(inv *toolrt.Invocation, seen string, fn func()) {
	inv.Emit = &watcher{seen: seen, fn: fn}
}

type watcher struct {
	recorder
	seen string
	once sync.Once
	fn   func()
}

func (w *watcher) Output(id kernel.ExecID, data []byte) error {
	w.mu.Lock()
	w.out = append(w.out, data...)
	hit := strings.Contains(string(w.out), w.seen)
	w.mu.Unlock()
	if hit {
		w.once.Do(w.fn)
	}
	return nil
}

// gated is a shell line that waits until the world has file name, which
// the test writes when the command may go on.
func gated(name string) string { return "while [ ! -e " + name + " ]; do sleep 0.01; done" }

// waitOutput waits until the output of inv's command contains want.
func (e shellEnv) waitOutput(t *testing.T, inv toolrt.Invocation, o toolrt.Outcome, want string) {
	t.Helper()
	h, err := domain.DecodeHandle(o.Deferred.Handle)
	if err != nil {
		t.Fatal(err)
	}
	var out []byte
	for !strings.Contains(string(out), want) {
		c, err := e.world.Process().Read(testCtx(t), execenv.StartKey(h.StartKey), int64(len(out)), 1<<16)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c.Data...)
		if c.Exit != nil && !strings.Contains(string(out), want) {
			t.Fatalf("command exited with %q, want %q", out, want)
		}
	}
}

// stdin runs write_stdin on session id and commits its read.
func (e shellEnv) stdin(t *testing.T, id kernel.ExecID, chars string, more ...any) toolrt.Outcome {
	t.Helper()
	m := map[string]any{"session_id": string(id), "chars": chars}
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i].(string)] = more[i+1]
	}
	b, _ := json.Marshal(m)
	inv := e.inv(app.ToolWriteStdin, string(b))
	o := e.exec(t, inv)
	e.s.commit(inv.Exec, o)
	return o
}

var errDown = errors.New("database down")

// generalTools are the general tools with d's ports, a fresh sessions
// fake where d has none: exec_command reads how far a model read it.
func generalTools(d app.GeneralDeps) []toolrt.Tool {
	if d.Clock == nil {
		d.Clock = wallClock{}
	}
	if d.Sessions == nil {
		s := newSessions(d.Clock)
		d.Sessions, d.Reads = s, s
	}
	return app.GeneralTools(d)
}

// fastClock runs scale times faster than the wall clock, so a ten-minute
// limit or a five-second silence passes in well under a second.
type fastClock struct {
	base  time.Time
	scale time.Duration
}

func newFastClock(scale time.Duration) fastClock { return fastClock{base: time.Now(), scale: scale} }

func (c fastClock) Now() time.Time { return c.base.Add(time.Since(c.base) * c.scale) }

func (c fastClock) NewTimer(d time.Duration) kernel.Timer {
	return wallTimer{time.NewTimer(d / c.scale)}
}
