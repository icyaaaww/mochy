package wiretest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// compatProc is one assembled server over a shared store, its readiness
// set by the test as Boot's Process would be. Its HTTP is served by a
// test server; its work loops run only after start.
type compatProc struct {
	t      *testing.T
	rt     app.Runtime
	srv    *httptest.Server
	client *http.Client
}

func newCompatProcWith(t *testing.T, db store.DB, opt wire.Options) *compatProc {
	t.Helper()
	rt := assembleWith(t, db, opt)
	p := &compatProc{t: t, rt: rt, srv: httptest.NewServer(rt.Handler()), client: &http.Client{Timeout: 30 * time.Second}}
	t.Cleanup(p.srv.Close)
	return p
}
func (p *compatProc) start() {
	p.t.Helper()
	if err := p.rt.Start(p.t.Context()); err != nil {
		p.t.Fatal(err)
	}
}

func (p *compatProc) request(method, path string, body any) *http.Request {
	p.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			p.t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(p.t.Context(), method, p.srv.URL+path, r)
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return req
}

// call sends a JSON request and decodes a JSON answer into out (nil skips).
func (p *compatProc) call(method, path string, body any, want int, out any) {
	p.t.Helper()
	resp, err := p.client.Do(p.request(method, path, body))
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		p.t.Fatalf("%s %s = %d %s, want %d", method, path, resp.StatusCode, b, want)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			p.t.Fatalf("%s %s: %s: %v", method, path, b, err)
		}
	}
}

// frame is one old SSE event.
type frame struct {
	id string
	ev map[string]any
}

func (f frame) typ() string { s, _ := f.ev["type"].(string); return s }

// oldStream is an open old event stream.
type oldStream struct {
	t    *testing.T
	resp *http.Response
	sc   *bufio.Scanner
}

// open sends req and returns its stream; a status other than 200 fails.
func (p *compatProc) open(req *http.Request) *oldStream {
	p.t.Helper()
	resp, err := p.client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		b, _ := io.ReadAll(resp.Body)
		p.t.Fatalf("%s %s = %d %s, want a stream", req.Method, req.URL.Path, resp.StatusCode, b)
	}
	return &oldStream{t: p.t, resp: resp, sc: bufio.NewScanner(resp.Body)}
}

// next reads the next frame; ok is false at the end of the stream.
func (s *oldStream) next() (frame, bool) {
	var f frame
	for s.sc.Scan() {
		line := s.sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			f.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "data: "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &f.ev); err != nil {
				s.t.Fatalf("frame %q: %v", line, err)
			}
			return f, true
		}
	}
	return f, false
}

// rest reads the stream to its end.
func (s *oldStream) rest() []frame {
	var fs []frame
	for f, ok := s.next(); ok; f, ok = s.next() {
		fs = append(fs, f)
	}
	return fs
}

func types(fs []frame) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.typ()
	}
	return out
}

// lastID is the id of the last frame of fs that has one.
func lastID(fs []frame) string {
	for i := len(fs) - 1; i >= 0; i-- {
		if fs[i].id != "" {
			return fs[i].id
		}
	}
	return ""
}

const sessions = "/api/v1/sessions/"

type oldMessage struct {
	ID       int64          `json:"id"`
	ParentID int64          `json:"parent_id"`
	Role     string         `json:"role"`
	Content  string         `json:"content"`
	Session  string         `json:"session"`
	Created  time.Time      `json:"created_at"`
	Starts   bool           `json:"starts_branch"`
	Extra    map[string]any `json:"extra"`
	Branch   *struct {
		Current int `json:"current"`
		Total   int `json:"total"`
		Options []struct {
			MessageID int64  `json:"message_id"`
			SessionID string `json:"session_id"`
		} `json:"options"`
	} `json:"branch"`
}

type oldHistory struct {
	Messages []oldMessage `json:"messages"`
}

// run is one finished old chat: its ids and frames.
type run struct {
	thread, session string
	frames          []frame
}

// send posts body and reads its stream to the end.
func (p *compatProc) send(body map[string]any) run {
	p.t.Helper()
	fs := p.open(p.request(http.MethodPost, "/api/v1/chat", body)).rest()
	if len(fs) == 0 || fs[0].typ() != "RUN_STARTED" {
		p.t.Fatalf("chat stream = %v, want RUN_STARTED first", types(fs))
	}
	if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
		p.t.Fatalf("chat ended %v (%v)", end.ev, types(fs))
	}
	th, _ := fs[0].ev["threadId"].(string)
	s, _ := fs[0].ev["sessionId"].(string)
	return run{thread: th, session: s, frames: fs}
}

func (p *compatProc) history(session string) oldHistory {
	p.t.Helper()
	var h oldHistory
	p.call(http.MethodGet, sessions+session, nil, http.StatusOK, &h)
	return h
}

func reached(t *testing.T, g *fakeoai.Gate) {
	t.Helper()
	select {
	case <-g.Reached():
	case <-time.After(15 * time.Second):
		t.Fatal("upstream gate not reached")
	}
}

const activityPath = "/api/v1/sessions/activity"

// oldRun is the old ActivityRun.
type oldRun struct {
	RunID   string `json:"run_id"`
	Session string `json:"session_id"`
	Status  string `json:"status"`
	Final   *int64 `json:"final_message_id"`
}

// oldEntry is the old BranchActivity, with Raw holding every key it sent.
type oldEntry struct {
	Session     string   `json:"session_id"`
	Tree        string   `json:"tree_id"`
	Title       string   `json:"title"`
	LastMessage string   `json:"last_message"`
	Pinned      bool     `json:"pinned"`
	UpdatedAt   string   `json:"updated_at"`
	Running     bool     `json:"running"`
	HasUnread   bool     `json:"has_unread"`
	Marked      bool     `json:"marked_unread"`
	ActiveRun   *oldRun  `json:"active_run"`
	LatestRun   *oldRun  `json:"latest_run"`
	UnreadRuns  []oldRun `json:"unread_runs"`
	PathEnd     int64    `json:"path_end"`
	Responders  []struct {
		Model string `json:"model"`
	} `json:"responders"`
}

type oldTree struct {
	Deleted  bool       `json:"deleted"`
	Version  int64      `json:"version"`
	Branches []oldEntry `json:"branches"`
}

type oldActivities struct {
	Activities map[string]oldTree `json:"activities"`
}

func upDeploy(up *fakeoai.Server) *wire.DeployConfig { return upDeployAt(up.URL()) }

// upDeployAt is the deployment whose one channel is the OpenAI-format
// upstream at baseURL.
func upDeployAt(baseURL string) *wire.DeployConfig {
	return &wire.DeployConfig{DefaultModel: "up-model", Channels: []wire.DeployChannel{{ID: "up", Name: "up", Format: "openai",
		BaseURL: baseURL, Key: kernel.NewSecret("sk-up"), Models: []wire.DeployBinding{{ID: "up-model"}}}}}
}

// upCall is one decoded upstream request: its messages and tool names.
type upCall struct {
	Model    string
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	Tools []struct {
		Function struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Parameters  any    `json:"parameters"`
		} `json:"function"`
	}
}
