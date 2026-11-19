package tasks

import (
	"context"
	"encoding/json"
	"errors"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// world is one owner's session b1 in tree t1 with task x1.
type world struct {
	err     error
	stopped []kernel.ExecID
}

func (w *world) BranchOwner(_ context.Context, b kernel.BranchID) (kernel.OwnerID, error) {
	if b != "b1" {
		return "", kit.ErrNoBranch
	}
	return "alice", nil
}

func (w *world) Status(context.Context, kernel.BranchID) (convdomain.BranchStatus, error) {
	return convdomain.BranchStatus{Owner: "alice", Tree: "t1"}, nil
}

func (w *world) Tasks(_ context.Context, _ kernel.Principal, tree kernel.TreeID) ([]execapp.TaskView, error) {
	if tree != "t1" {
		return nil, errors.New("wrong tree")
	}
	return []execapp.TaskView{{ID: "x1", Status: "running"}}, w.err
}

func (w *world) StopTask(_ context.Context, _ kernel.Principal, tree kernel.TreeID, id kernel.ExecID) (execapp.TaskView, error) {
	w.stopped = append(w.stopped, id)
	if id != "x1" || tree != "t1" {
		return execapp.TaskView{}, execapp.ErrTaskNotFound
	}
	return execapp.TaskView{ID: id, Status: "cancelled"}, w.err
}

func serve(d *deps, who, method, path string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	d.register(mux)
	req := httptest.NewRequest(method, path, nil)
	if who != "" {
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: kernel.OwnerID(who)}))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// The old task routes: the list and the cancel answer the session's tasks
// to its owner only; an unknown task is NOT_FOUND, someone else's session
// forbidden, an unwired service 503 (old internal/api/background.go).
func TestTaskRoutes(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, c := range []struct {
		name, who, method, path, body string
		status                        int
		unwired                       bool
	}{
		{name: "list", who: "alice", method: "GET", path: "/v1/sessions/b1/tasks", status: 200, body: `{"tasks":[{"id":"x1"`},
		{name: "cancel", who: "alice", method: "POST", path: "/v1/sessions/b1/tasks/x1/cancel", status: 200, body: `{"id":"x1"`},
		{name: "unknown task", who: "alice", method: "POST", path: "/v1/sessions/b1/tasks/x9/cancel", status: 404, body: `{"code":"NOT_FOUND","error":"background task not found"}`},
		{name: "another owner", who: "bob", method: "GET", path: "/v1/sessions/b1/tasks", status: 403},
		{name: "another owner cancels", who: "bob", method: "POST", path: "/v1/sessions/b1/tasks/x1/cancel", status: 403},
		{name: "no session", who: "alice", method: "GET", path: "/v1/sessions/b2/tasks", status: 404},
		{name: "unwired", who: "alice", method: "GET", path: "/v1/sessions/b1/tasks", status: 503, unwired: true, body: "background tasks unavailable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := &world{}
			d := &deps{tasks: w, trees: w, owners: w, log: quiet}
			if c.unwired {
				d.tasks = nil
			}
			rec := serve(d, c.who, c.method, c.path)
			if rec.Code != c.status {
				t.Fatalf("status %d body %s", rec.Code, rec.Body)
			}
			if len(rec.Body.String()) < len(c.body) || rec.Body.String()[:len(c.body)] != c.body {
				t.Fatalf("body %s; want prefix %s", rec.Body, c.body)
			}
			if c.who == "bob" && len(w.stopped) > 0 {
				t.Fatal("another owner's cancel reached the task")
			}
		})
	}
}

// An empty list is an empty array, not null: the old client reads .tasks.
func TestTaskListEmpty(t *testing.T) {
	d := &deps{tasks: &empty{}, trees: &world{}, owners: &world{}, log: slog.Default()}
	var body struct{ Tasks []execapp.TaskView }
	rec := serve(d, "alice", "GET", "/v1/sessions/b1/tasks")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Tasks == nil {
		t.Fatalf("body %s", rec.Body)
	}
}

type empty struct{ world }

func (*empty) Tasks(context.Context, kernel.Principal, kernel.TreeID) ([]execapp.TaskView, error) {
	return nil, nil
}

// streams serves one sub-agent stream with two ended rounds (x1's) and
// fails or misses the others as set.
type streams struct{ err error }

func (s streams) Head(_ context.Context, _ kernel.Principal, id kernel.ExecID) (execdomain.StreamHead, error) {
	if id != "x1" {
		return execdomain.StreamHead{}, s.err
	}
	return execdomain.Fold(subStream, nil), nil
}

func (s streams) Follow(_ context.Context, _ kernel.Principal, _ kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
	return func(yield func(execapp.FollowItem, error) bool) {
		for _, c := range subStream[cur.Offset:] {
			if !yield(execapp.FollowItem{Chunk: &c}, nil) {
				return
			}
		}
	}
}

// subStream: rounds 1 and 2 ended, 3 open.
var subStream = []execdomain.Chunk{
	{Seq: 1, Gen: 1, Round: 1, Kind: execdomain.ChunkGenStart},
	{Seq: 2, Gen: 1, Round: 2, Kind: execdomain.ChunkRound},
	{Seq: 3, Gen: 1, Round: 2, Kind: execdomain.ChunkData, Payload: []byte(`{"type":"TEXT_MESSAGE_END","messageId":"m"}`)},
	{Seq: 4, Gen: 1, Round: 3, Kind: execdomain.ChunkRound},
}

type agentTasks struct{ world }

func (*agentTasks) Tasks(context.Context, kernel.Principal, kernel.TreeID) ([]execapp.TaskView, error) {
	return []execapp.TaskView{{ID: "x1", Tool: "Agent", Status: "running"}, {ID: "x2", Tool: "Bash", Status: "running"},
		{ID: "x3", Tool: "Agent", Status: "completed"}}, nil
}

func (*agentTasks) StopTask(_ context.Context, _ kernel.Principal, _ kernel.TreeID, id kernel.ExecID) (execapp.TaskView, error) {
	return execapp.TaskView{ID: id, Tool: "Agent", Status: "cancelled"}, nil
}

// Ports the old task view's rounds (taskViewColumns): a sub-agent task
// shows the rounds its stream ended, after the other keys; a task of
// another tool and one whose stream is gone have none, and the key is
// left out as the old omitempty did; any other read failure fails the
// list. The cancel answers the same view.
func TestTaskRounds(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := &deps{tasks: &agentTasks{}, trees: &world{}, owners: &world{}, streams: streams{err: execapp.ErrNotFound}, log: quiet}
	rec := serve(d, "alice", "GET", "/v1/sessions/b1/tasks")
	var body struct{ Tasks []map[string]json.RawMessage }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Tasks) != 3 {
		t.Fatalf("body %s", rec.Body)
	}
	if r := string(body.Tasks[0]["rounds"]); r != "2" {
		t.Fatalf("sub-agent rounds %s", r)
	}
	for _, i := range []int{1, 2} {
		if _, ok := body.Tasks[i]["rounds"]; ok {
			t.Fatalf("task %d shows rounds: %s", i, rec.Body)
		}
	}
	if !strings.Contains(rec.Body.String(), `"tool":"Agent","status":"running","created_at":"0001-01-01T00:00:00Z","started_at":"0001-01-01T00:00:00Z","rounds":2}`) {
		t.Fatalf("rounds not last: %s", rec.Body)
	}
	if rec := serve(d, "alice", "POST", "/v1/sessions/b1/tasks/x1/cancel"); !strings.HasSuffix(strings.TrimSpace(rec.Body.String()), `"rounds":2}`) {
		t.Fatalf("cancel %s", rec.Body)
	}
	d.streams = streams{err: errors.New("db down")}
	if rec := serve(d, "alice", "GET", "/v1/sessions/b1/tasks"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("a failed read answered %d %s", rec.Code, rec.Body)
	}
}

// runTasks are tasks of runs r1 (the client's run-1), r2 (no admit key)
// and r9 (gone), two of them r1's.
type runTasks struct{ world }

func (*runTasks) Tasks(context.Context, kernel.Principal, kernel.TreeID) ([]execapp.TaskView, error) {
	return []execapp.TaskView{{ID: "x1", Run: "r1"}, {ID: "x2", Run: "r1"}, {ID: "x3", Run: "r2"}, {ID: "x4", Run: "r9"}}, nil
}

func (*runTasks) StopTask(_ context.Context, _ kernel.Principal, _ kernel.TreeID, id kernel.ExecID) (execapp.TaskView, error) {
	return execapp.TaskView{ID: id, Run: "r1", Status: "cancelled"}, nil
}

// runReads serves r1 and r2, counting reads; err fails every read.
type runReads struct {
	kit.Runs
	reads int
	err   error
}

func (r *runReads) Get(_ context.Context, id kernel.RunID) (rundomain.Record, error) {
	r.reads++
	switch {
	case r.err != nil:
		return rundomain.Record{}, r.err
	case id == "r1":
		return rundomain.Record{ID: id, AdmitKey: "run-1"}, nil
	case id == "r2":
		return rundomain.Record{ID: id}, nil
	}
	return rundomain.Record{}, rundomain.ErrRunNotFound
}

// The old task view's run_id is the runId the client sent, the one
// RUN_STARTED, the active runs and activity show (old Execution.RunID); a
// run with no client id, or one already gone, keeps the native id. Each run is
// read once per answer, and a failed read fails it.
func TestTaskRunIsTheClientsRunID(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	runs := &runReads{}
	d := &deps{tasks: &runTasks{}, trees: &world{}, owners: &world{}, runs: runs, log: quiet}
	rec := serve(d, "alice", "GET", "/v1/sessions/b1/tasks")
	var body struct {
		Tasks []struct {
			RunID string `json:"run_id"`
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Tasks) != 4 {
		t.Fatalf("body %s", rec.Body)
	}
	got := []string{body.Tasks[0].RunID, body.Tasks[1].RunID, body.Tasks[2].RunID, body.Tasks[3].RunID}
	if want := []string{"run-1", "run-1", "r2", "r9"}; strings.Join(got, ",") != strings.Join(want, ",") || runs.reads != 3 {
		t.Fatalf("run ids %v after %d reads; want %v after 3", got, runs.reads, want)
	}
	if rec := serve(d, "alice", "POST", "/v1/sessions/b1/tasks/x1/cancel"); !strings.Contains(rec.Body.String(), `"run_id":"run-1"`) {
		t.Fatalf("cancel %s", rec.Body)
	}
	runs.err = errors.New("db down")
	if rec := serve(d, "alice", "GET", "/v1/sessions/b1/tasks"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("a failed run read answered %d %s", rec.Code, rec.Body)
	}
}
