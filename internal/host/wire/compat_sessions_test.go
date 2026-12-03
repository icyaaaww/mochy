package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// oldMessage is one SessionMessage of the old history routes.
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

// messageID is the messageId of the run's text message.
func (r run) messageID() string {
	for _, f := range r.frames {
		if f.typ() == "TEXT_MESSAGE_START" {
			id, _ := f.ev["messageId"].(string)
			return id
		}
	}
	return ""
}

func (p *compatProc) history(session string) oldHistory {
	p.t.Helper()
	var h oldHistory
	p.call(http.MethodGet, sessions+session, nil, http.StatusOK, &h)
	return h
}

// gated is a reply that holds after its first text until g opens.
func gated(g *fakeoai.Gate, text string) fakeoai.Reply {
	return fakeoai.Reply{Content: []string{text, " more"}, Hold: g, HoldBefore: 2}
}

func reached(t *testing.T, g *fakeoai.Gate) {
	t.Helper()
	select {
	case <-g.Reached():
	case <-time.After(15 * time.Second):
		t.Fatal("upstream gate not reached")
	}
}

// Delete (conversation row 47/delete, code:execution#81): deleting a
// running branch stops it here and ends its stream; its queued input is
// not delivered and nothing wakes; a sibling forked from the same message
// keeps streaming to its end. The deleted branch is then 404 on every
// session route, and a second delete is 404 too. Pin answers 204, a tree
// id 404 (conversation row 20), a body without pinned 400.
func TestCompatDeleteRunningBranch(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		gb, gc := fakeoai.NewGate(), fakeoai.NewGate()
		up := fakeoai.New(t, fakeoai.Text("root answer"), gated(gb, "doomed"), gated(gc, "kept"), fakeoai.Text("spare"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		root := p.send(p.chat("run-root", "", "Plan it"))
		h := p.history(root.session)
		fork := func(id string) *oldStream {
			b := p.chat(id, root.session, "Retry it")
			b["threadId"], b["branchParentMessageId"] = root.thread, h.Messages[0].ID
			return p.open(p.request(http.MethodPost, "/api/v1/chat", b))
		}
		doomed := fork("run-doomed")
		reached(t, gb)
		ds := doomed.until("TEXT_MESSAGE_CONTENT")
		doomedID, _ := ds[0].ev["sessionId"].(string)
		kept := fork("run-kept")
		reached(t, gc)
		ks := kept.until("TEXT_MESSAGE_CONTENT")
		var rc map[string]any
		p.call(http.MethodPost, sessions+doomedID+"/inbox", map[string]any{"role": "user",
			"content": []any{map[string]any{"type": "text", "text": "queued"}}}, http.StatusCreated, &rc)

		p.call(http.MethodDelete, sessions+doomedID, nil, http.StatusNoContent, nil)
		if rest := doomed.rest(); len(rest) == 0 || rest[len(rest)-1].typ() == "RUN_FINISHED" {
			t.Fatalf("deleted branch stream ended %v, want a stop", types(rest))
		}
		gc.Release()
		if fs := append(ks, kept.rest()...); fs[len(fs)-1].typ() != "RUN_FINISHED" {
			t.Fatalf("sibling stream = %v, want RUN_FINISHED", types(fs))
		}
		eventuallyWire(t, "deleted branch work is settled", func() bool {
			var pending int
			err := db.Read(t.Context(), func(_ context.Context, snap store.Snapshot) error {
				return query.Of(snap).QueryRow(`SELECT
                    (SELECT count(*) FROM inbox_items WHERE branch = ? AND state IN ('pending', 'claimed')) +
                    (SELECT count(*) FROM execution_executions WHERE branch = ? AND state IN ('live', 'stopping'))`, doomedID, doomedID).Scan(&pending)
			})
			if err != nil {
				t.Fatal(err)
			}
			return pending == 0
		})
		if n := len(up.Requests()); n != 3 {
			t.Fatalf("upstream requests = %d, want 3: the deleted branch's queued input woke a run", n)
		}
		var nf map[string]string
		p.call(http.MethodGet, sessions+doomedID, nil, http.StatusNotFound, &nf)
		p.call(http.MethodDelete, sessions+doomedID, nil, http.StatusNotFound, &nf)
		p.call(http.MethodGet, sessions+doomedID+"/tree", nil, http.StatusNotFound, &nf)

		var tree oldHistory
		p.call(http.MethodGet, sessions+root.session+"/tree", nil, http.StatusOK, &tree)
		if len(tree.Messages) != 4 || tree.Messages[3].Content != "kept more" {
			t.Fatalf("tree after delete = %+v, want the root's two rows and the kept branch's two", tree.Messages)
		}
		p.call(http.MethodPatch, sessions+root.session, map[string]any{"pinned": true}, http.StatusNoContent, nil)
		p.call(http.MethodPatch, sessions+root.thread, map[string]any{"pinned": true}, http.StatusNotFound, &nf)
		p.call(http.MethodPatch, sessions+root.session, map[string]any{}, http.StatusBadRequest, &nf)
	})
}

// Regenerate (s12, chat row 23, commits-1#49): the regenerated branch
// shares the user message, adds no user row, and both answers form a
// 2-option switcher; created_at is set; the history's _message_uid of an
// answer is its stream messageId; leaf of the first branch is itself; a
// regenerate naming another tree is RUN_ERROR forbidden.
func TestCompatRegenerateHistory(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("first take"), fakeoai.Text("second take"), fakeoai.Text("other"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		first := p.send(p.chat("run-a", "", "Explain the cache layer"))
		h := p.history(first.session)
		if len(h.Messages) != 2 || h.Messages[0].Role != "user" || h.Messages[1].ParentID != h.Messages[0].ID {
			t.Fatalf("history = %+v", h)
		}
		for _, m := range h.Messages {
			if m.Created.IsZero() || time.Since(m.Created) > time.Minute || m.Session != first.session {
				t.Fatalf("message %+v: created_at or session wrong", m)
			}
		}
		if uid := h.Messages[1].Extra["_message_uid"]; uid != first.messageID() || uid == "" {
			t.Fatalf("_message_uid = %v, stream messageId %q", uid, first.messageID())
		}
		mid := p.open(p.request(http.MethodGet, sessions+first.session+"/events?offset="+first.frames[2].id, nil)).rest()
		for _, f := range mid {
			if id, ok := f.ev["messageId"]; ok && id != first.messageID() {
				t.Fatalf("resumed messageId %v, history uid %v", id, first.messageID())
			}
		}
		body := p.chat("run-b", first.session, "Explain the cache layer")
		body["threadId"], body["regenerate"], body["branchParentMessageId"] = first.thread, true, h.Messages[0].ID
		second := p.send(body)
		if second.thread != first.thread || second.session == first.session {
			t.Fatalf("regenerate ran on %s/%s, first %s/%s", second.thread, second.session, first.thread, first.session)
		}
		g := p.history(second.session)
		if len(g.Messages) != 2 || g.Messages[0].ID != h.Messages[0].ID || g.Messages[1].Content != "second take" {
			t.Fatalf("regenerated history = %+v", g)
		}
		if b := g.Messages[1].Branch; b == nil || b.Total != 2 || b.Current != 2 || !g.Messages[1].Starts {
			t.Fatalf("answer switcher = %+v", g.Messages[1])
		}
		if g.Messages[0].Branch != nil {
			t.Fatalf("user message switcher = %+v, want none", g.Messages[0].Branch)
		}
		var leaf map[string]string
		p.call(http.MethodGet, sessions+first.session+"/leaf", nil, http.StatusOK, &leaf)
		if leaf["session_id"] != first.session {
			t.Fatalf("leaf = %v", leaf)
		}
		other := p.send(p.chat("run-c", "", "Another topic"))
		cross := p.chat("run-d", first.session, "x")
		cross["threadId"], cross["regenerate"] = other.thread, true
		fs := p.open(p.request(http.MethodPost, "/api/v1/chat", cross)).rest()
		if len(fs) != 1 || fs[0].ev["code"] != "forbidden" || fs[0].ev["message"] != "forbidden" {
			t.Fatalf("cross-tree regenerate = %v", fs)
		}
	})
}

// A root edit (s13, conversation rows 45/46, code:conversation#64): a
// branchFromRoot send opens a second root in the same tree; both root
// user messages show <n/2>, the tree route returns both branches' rows.
func TestCompatRootEditSwitcher(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("big plan"), fakeoai.Text("small plan"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		a := p.send(p.chat("run-a", "", "Plan the migration"))
		body := p.chat("run-b", a.session, "Plan a smaller step")
		body["threadId"], body["branchFromRoot"] = a.thread, true
		b := p.send(body)
		if b.thread != a.thread || b.session == a.session {
			t.Fatalf("root edit ran on %s/%s", b.thread, b.session)
		}
		for i, s := range []string{a.session, b.session} {
			h := p.history(s)
			m := h.Messages[0]
			if len(h.Messages) != 2 || m.ParentID != 0 || m.Branch == nil || m.Branch.Total != 2 || m.Branch.Current != i+1 || !m.Starts {
				t.Fatalf("history of %s = %+v", s, h.Messages)
			}
		}
		var tree oldHistory
		p.call(http.MethodGet, sessions+a.session+"/tree", nil, http.StatusOK, &tree)
		if len(tree.Messages) != 4 {
			t.Fatalf("tree = %+v", tree.Messages)
		}
	})
}

// Leaf requests far beyond the read pool (8 on SQLite, 25 on PG) all
// answer: a leaf read holds one pooled connection, never a second while
// the first is held, so concurrent leaves cannot starve each other.
func TestCompatLeafConcurrentBeyondPool(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("hi"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		r := p.send(p.chat("run-a", "", "hello"))
		const n = 64
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		start := make(chan struct{})
		errs := make(chan error, n)
		for range n {
			go func() {
				<-start
				errs <- leafOf(ctx, p, r.session)
			}()
		}
		close(start)
		for range n {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	})
}

// leafOf asks the leaf of session and checks it is session itself.
func leafOf(ctx context.Context, p *compatProc, session string) error {
	req := p.request(http.MethodGet, sessions+session+"/leaf", nil).WithContext(ctx)
	resp, err := testClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || out["session_id"] != session {
		return fmt.Errorf("leaf = %d %v, want 200 %s", resp.StatusCode, out, session)
	}
	return nil
}

// Every session route reading who owns {id} answers another owner's live
// branch and an unknown branch with the old status and body, whoever
// asks: the branch, tree and leaf reads authorize once, on the branch.
func TestCompatSessionOwnerAndUnknown(t *testing.T) {
	t.Parallel()
	const (
		forbidden   = `403 {"error":"forbidden"}`
		forbiddenC  = `403 {"code":"forbidden","error":"forbidden"}`
		notFound    = `404 {"error":"session not found"}`
		noSession   = `404 {"code":"NOT_FOUND","error":"session not found"}`
		noBranch    = `404 {"code":"NOT_FOUND","error":"compat: no such branch: b-unknown: wire: branch deleted"}`
		plain403    = "403 Forbidden"
		plain404    = "404 Not Found"
		unknownID   = "b-unknown"
		machineBody = `{"machine_id":""}`
	)
	routes := []struct{ method, path, body, other, unknown string }{
		{http.MethodGet, "", "", forbidden, notFound},
		{http.MethodGet, "/tree", "", forbidden, notFound},
		{http.MethodGet, "/leaf", "", forbidden, notFound},
		{http.MethodGet, "/machine", "", forbidden, forbidden},
		{http.MethodPut, "/machine", machineBody, forbidden, forbidden},
		{http.MethodPatch, "", `{"pinned":true}`, forbidden, notFound},
		{http.MethodGet, "/inbox", "", forbiddenC, noBranch},
		{http.MethodGet, "/questions", "", noSession, noSession},
		{http.MethodGet, "/tasks", "", forbiddenC, noBranch},
		{http.MethodPut, "/read", `{"read":true}`, plain403, plain404},
		{http.MethodPost, "/read", `{"run_ids":[]}`, plain403, plain404},
		{http.MethodDelete, "", "", forbidden, notFound},
	}
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("hi"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		live := p.send(p.chat("run-a", "", "hello")).session
		get := func(token, id, method, path, body string) string {
			req, err := http.NewRequestWithContext(t.Context(), method, p.srv.URL+sessions+id+path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			resp, err := testClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			return fmt.Sprintf("%d %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		for _, r := range routes {
			for _, c := range []struct{ token, id, want string }{
				{otherToken, live, r.other}, {otherToken, unknownID, r.unknown}, {testToken, unknownID, r.unknown},
			} {
				if got := get(c.token, c.id, r.method, r.path, r.body); got != c.want {
					t.Errorf("%s %s%s as %s = %s, want %s", r.method, c.id, r.path, c.token, got, c.want)
				}
			}
		}
		p.call(http.MethodGet, sessions+live+"/tree", nil, http.StatusOK, nil)
	})
}
