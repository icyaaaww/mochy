package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/identity"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

const owner kernel.OwnerID = "u1"

// world is the native state the routes read, written by hand per test.
type world struct {
	t       *testing.T
	runs    map[kernel.RunID]*rundomain.Record
	streams map[kernel.ExecID][]execdomain.Chunk
	items   []inboxdomain.Item
	models  []modelapp.ModelEntry
	last    map[kernel.TreeID]kernel.BranchID
	trees   map[kernel.BranchID]kernel.TreeID
	// owners are the branches not of owner's.
	owners map[kernel.BranchID]kernel.OwnerID

	admitOut  runapp.AdmitOutput
	admitErr  error
	admitted  []any // the inputs of every admission call
	onAdmit   func(any)
	cancels   []execapp.CancelCmd
	cancelErr error
	stopKeys  []rundomain.AdmitKey
	stopErr   error
	draining  bool
	images    imageStore
	// switches are what the routes were asked, switchErr what a switch-now answers.
	switches  []string
	switchErr error
}

func newWorld(t *testing.T) *world {
	return &world{t: t, runs: map[kernel.RunID]*rundomain.Record{}, streams: map[kernel.ExecID][]execdomain.Chunk{},
		last: map[kernel.TreeID]kernel.BranchID{}, trees: map[kernel.BranchID]kernel.TreeID{},
		owners: map[kernel.BranchID]kernel.OwnerID{},
		models: []modelapp.ModelEntry{{ID: "mdl1", Name: "difftest-model", Caps: modeldomain.Capabilities{
			Thinking: modeldomain.ThinkingSupport{Levels: []kernel.ThinkingLevel{"off", "medium"}, Default: "medium"}}}}}
}

// addRun stores a root run of owner on branch b, its root execution the
// same id; ended runs carry outcome o.
func (w *world) addRun(id kernel.RunID, b kernel.BranchID, key rundomain.AdmitKey, o *execdomain.Outcome, at time.Time) *rundomain.Record {
	return w.addConfigRun(id, b, key, agentdomain.RunConfig{
		Source: agentdomain.PresetRef{Kind: agentdomain.RefBuiltin, ID: "builtin:chat", Version: 1},
		Model:  "mdl1", Mode: agentdomain.ModeChat,
	}, o, at)
}

func (w *world) addConfigRun(id kernel.RunID, b kernel.BranchID, key rundomain.AdmitKey, rc agentdomain.RunConfig, o *execdomain.Outcome, at time.Time) *rundomain.Record {
	w.t.Helper()
	cfg, err := agentapp.EncodeRunConfig(rc, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	r := &rundomain.Record{ID: id, Owner: owner, Tree: "t1", Branch: b, Kind: rundomain.KindUser, AdmitKey: key,
		Config:  rundomain.ConfigSnapshot{Body: cfg, Mode: rc.Mode},
		Lineage: rundomain.Lineage{Root: id, RootBranch: b}, State: execdomain.StateLive, AdmittedAt: at}
	if o != nil {
		r.State, r.Outcome = execdomain.StateEnded, *o
	}
	w.runs[id] = r
	return r
}

// The fakes of the ports chat declares, all over world.
type (
	fakeAdmit   struct{ w *world }
	fakeExec    struct{ w *world }
	fakeStop    struct{ w *world }
	fakeQueue   struct{ w *world }
	fakeModels  struct{ w *world }
	fakeRuns    struct{ w *world }
	fakeStreams struct{ w *world }
	fakeBranch  struct{ w *world }
)

func (f fakeAdmit) Send(_ context.Context, _ kernel.Principal, in runapp.SendInput) (runapp.AdmitOutput, error) {
	f.w.admitted = append(f.w.admitted, in)
	if f.w.onAdmit != nil {
		f.w.onAdmit(in)
	}
	return f.w.admitOut, f.w.admitErr
}

func (f fakeAdmit) AdmitRun(_ context.Context, _ kernel.Principal, in runapp.AdmitRunInput) (runapp.AdmitOutput, error) {
	f.w.admitted = append(f.w.admitted, in)
	return f.w.admitOut, f.w.admitErr
}

func (f fakeAdmit) ContinueWith(_ context.Context, _ kernel.Principal, in runapp.ContinueInput) (runapp.AdmitOutput, error) {
	f.w.admitted = append(f.w.admitted, in)
	return f.w.admitOut, f.w.admitErr
}

func (f fakeAdmit) Regenerate(_ context.Context, _ kernel.Principal, in runapp.RegenerateInput) (runapp.AdmitOutput, error) {
	f.w.admitted = append(f.w.admitted, in)
	return f.w.admitOut, f.w.admitErr
}

// Follow reads the stored chunks from cur, resolved as execution/app does;
// it ends at the last chunk, which tests make a Seal.
func (f fakeExec) Follow(_ context.Context, _ kernel.Principal, id kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
	return func(yield func(execapp.FollowItem, error) bool) {
		cs, ok := f.w.streams[id]
		if !ok {
			yield(execapp.FollowItem{}, execapp.ErrNotFound)
			return
		}
		plan, err := execdomain.Resume(cur, execdomain.Fold(cs, nil))
		if err != nil || plan.Mode != execdomain.ResumeRead {
			if err != nil {
				yield(execapp.FollowItem{}, err)
			}
			return
		}
		for _, c := range cs[plan.FromSeq-1:] {
			if !yield(execapp.FollowItem{Reset: c.Kind == execdomain.ChunkGenStart, Round: c.Round, Chunk: &c}, nil) {
				return
			}
		}
	}
}

func (f fakeExec) Head(ctx context.Context, p kernel.Principal, id kernel.ExecID) (execdomain.StreamHead, error) {
	return fakeStreams(f).Head(ctx, p, id)
}

// Delegations: the runs these tests stream delegate to nobody.
func (fakeExec) ForegroundCalls(context.Context, kernel.Principal, kernel.ExecID, []string) iter.Seq2[[]execapp.Delegation, error] {
	return func(yield func([]execapp.Delegation, error) bool) { yield(nil, nil) }
}

func (f fakeExec) Cancel(_ context.Context, c execapp.CancelCmd) (execapp.CancelResult, error) {
	f.w.cancels = append(f.w.cancels, c)
	return execapp.CancelResult{}, f.w.cancelErr
}

func (f fakeStop) Do(_ context.Context, _ kernel.Principal, k rundomain.AdmitKey) error {
	f.w.stopKeys = append(f.w.stopKeys, k)
	return f.w.stopErr
}

func (f fakeQueue) Do(_ context.Context, _ kernel.Principal, b kernel.BranchID) ([]inboxdomain.Item, error) {
	var out []inboxdomain.Item
	for _, it := range f.w.items {
		if it.Branch() == b {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f fakeModels) List(context.Context, kernel.OwnerID) ([]modelapp.ModelEntry, error) {
	return f.w.models, nil
}

func (f fakeRuns) Get(_ context.Context, id kernel.RunID) (rundomain.Record, error) {
	if r, ok := f.w.runs[id]; ok {
		return *r, nil
	}
	return rundomain.Record{}, rundomain.ErrRunNotFound
}

// pick returns the newest run of b that keep accepts.
func (f fakeRuns) pick(b kernel.BranchID, keep func(*rundomain.Record) bool) *rundomain.Record {
	var out *rundomain.Record
	for _, r := range f.w.runs {
		if r.Branch == b && keep(r) && (out == nil || r.AdmittedAt.After(out.AdmittedAt)) {
			out = r
		}
	}
	return out
}

func (f fakeRuns) Active(_ context.Context, b kernel.BranchID) (*rundomain.Record, error) {
	return f.pick(b, func(r *rundomain.Record) bool { return !r.Ended() }), nil
}

func (f fakeRuns) Last(_ context.Context, b kernel.BranchID) (*rundomain.Record, error) {
	return f.pick(b, func(*rundomain.Record) bool { return true }), nil
}

func (f fakeRuns) LastAgent(_ context.Context, _ kernel.TreeID, b kernel.BranchID) (*rundomain.Record, error) {
	return f.pick(b, func(r *rundomain.Record) bool { return r.Config.Mode == "agent" }), nil
}

func (f fakeRuns) Origin(context.Context, kernel.BranchID) (*execapp.SubagentOrigin, error) {
	return nil, nil
}

func (f fakeRuns) ByAdmitKey(context.Context, kernel.OwnerID, rundomain.AdmitKey) (*rundomain.Record, error) {
	return nil, nil
}

func (f fakeRuns) ListActive(_ context.Context, o kernel.OwnerID) ([]rundomain.Record, error) {
	var out []rundomain.Record
	for _, r := range f.w.runs {
		if r.Owner == o && !r.Ended() {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (f fakeStreams) Head(_ context.Context, _ kernel.Principal, id kernel.ExecID) (execdomain.StreamHead, error) {
	cs, ok := f.w.streams[id]
	if !ok {
		return execdomain.StreamHead{}, execapp.ErrNotFound
	}
	return execdomain.Fold(cs, nil), nil
}

func (f fakeBranch) LastActiveBranch(_ context.Context, _ kernel.OwnerID, t kernel.TreeID) (kernel.BranchID, error) {
	if b, ok := f.w.last[t]; ok {
		return b, nil
	}
	return "", convdomain.ErrTreeNotFound
}

// Status is a branch's tree: trees[b] when set, else t1, the tree addRun
// puts every run in; its owner is owners[b] when set, else owner.
func (f fakeBranch) Status(_ context.Context, b kernel.BranchID) (convdomain.BranchStatus, error) {
	st := convdomain.BranchStatus{Tree: "t1", Owner: owner}
	if t, ok := f.w.trees[b]; ok {
		st.Tree = t
	}
	if o, ok := f.w.owners[b]; ok {
		st.Owner = o
	}
	return st, nil
}

type fakeRoutes struct{ w *world }

func (f fakeRoutes) SwitchNow(_ context.Context, _ kernel.OwnerID, b kernel.BranchID, m modeldomain.ModelID, from, to string) error {
	if m != "mdl1" {
		f.w.t.Fatalf("switch-now for model %q, want the run's", m)
	}
	f.w.switches = append(f.w.switches, string(b)+" "+from+">"+to)
	return f.w.switchErr
}

// handler serves the chat routes over w as owner.
func (w *world) handler() http.Handler {
	d := &deps{admit: fakeAdmit{w}, exec: fakeExec{w}, stop: fakeStop{w}, queue: fakeQueue{w}, models: fakeModels{w},
		images: w.images, routes: fakeRoutes{w}, branches: fakeBranch{w}, runs: fakeRuns{w}, queries: runapp.NewQueries(fakeRuns{w}), streams: fakeStreams{w},
		draining: func() bool { return w.draining }, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mux := http.NewServeMux()
	d.register(mux)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(rw, r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: owner})))
	})
}

// do sends one request; body is JSON-encoded unless it is a string.
func (w *world) do(method, path string, body any, header ...string) *httptest.ResponseRecorder {
	w.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			w.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, path, rd)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if v := recover(); v != nil && v != http.ErrAbortHandler {
				panic(v)
			}
		}()
		w.handler().ServeHTTP(rec, r)
	}()
	return rec
}

// stream stores exec's chunks: a GenStart, a Round, then one data chunk
// per event, then a Seal with o.
func (w *world) stream(x kernel.ExecID, o execdomain.Outcome, evs ...runevent.Event) {
	w.t.Helper()
	cs := []execdomain.Chunk{{Seq: 1, Gen: 1, Kind: execdomain.ChunkGenStart}, {Seq: 2, Gen: 1, Round: 1, Kind: execdomain.ChunkRound, After: "n0"}}
	for _, ev := range evs {
		b, err := json.Marshal(ev)
		if err != nil {
			w.t.Fatal(err)
		}
		cs = append(cs, execdomain.Chunk{Seq: int64(len(cs) + 1), Gen: 1, Round: 1, Kind: execdomain.ChunkData, Payload: b})
	}
	cs = append(cs, execdomain.Chunk{Seq: int64(len(cs) + 1), Gen: 1, Round: 1, Kind: execdomain.ChunkSeal, Outcome: o})
	w.streams[x] = cs
}

// event is one SSE frame: id -1 without an id line.
type event struct {
	id int64
	m  map[string]any
}

func events(t *testing.T, rec *httptest.ResponseRecorder) []event {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q (status %d, body %s), want an event stream", ct, rec.Code, rec.Body.String())
	}
	var out []event
	cur := event{id: -1}
	sc := bufio.NewScanner(strings.NewReader(rec.Body.String()))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if cur.m != nil {
				out = append(out, cur)
			}
			cur = event{id: -1}
		case strings.HasPrefix(line, "id: "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "id: ")), &cur.id); err != nil {
				t.Fatal(err)
			}
		case strings.HasPrefix(line, "data: "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &cur.m); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out
}

// jsonBody decodes a JSON response.
func jsonBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type %q (status %d, body %s), want JSON", ct, rec.Code, rec.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func userMessage(text string) map[string]any {
	return map[string]any{"id": "c1", "role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}
}
