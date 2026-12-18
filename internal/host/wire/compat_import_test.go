package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

type importResult struct {
	Index      int     `json:"index"`
	Status     string  `json:"status"`
	TreeID     string  `json:"tree_id"`
	SessionID  string  `json:"session_id"`
	MessageIDs []int64 `json:"message_ids"`
	Error      *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (p *compatProc) importBatch(body map[string]any, want int) []importResult {
	p.t.Helper()
	var out struct {
		Results []importResult `json:"results"`
	}
	p.call(http.MethodPost, "/api/v1/conversation-imports", body, want, &out)
	return out.Results
}

// raw reads path as JSON values, so every key the route sent is compared.
func (p *compatProc) raw(path string) any {
	p.t.Helper()
	var v any
	p.call(http.MethodGet, path, nil, http.StatusOK, &v)
	return v
}

// strip drops the keys that name one tree or one moment from v, at any
// depth: ids, times, run and client message ids, and what a run leaves on
// its reply (the provider's request id, the finish reason, content timing
// and speaker metadata), which an import is not given.
func strip(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			switch k {
			case "id", "parent_id", "session", "session_id", "tree_id", "message_id", "created_at", "updated_at",
				"_message_uid", "path_end", "read_up_to", "version", "final_message_id", "run_id", "latest_run",
				"unread_runs", "has_unread", "client_run_id", "openai-request-id", "response_meta",
				"instructions_hash", "epoch_has_memory", "_reply_run", "_content_timing", "_speaker_model":
				continue
			}
			value := strip(e)
			if extra, ok := value.(map[string]any); k == "extra" && ok && len(extra) == 0 {
				continue
			}
			out[k] = value
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = strip(e)
		}
		return out
	}
	return v
}

// An imported conversation reads like the same conversation written by a
// run on every read path: history, the tree, the activity list and the
// branch history read from the node index. Only ids, times and what a run
// leaves (its id, its read state) differ. A run then continues it as any
// branch.
func TestCompatImportReadsAsWritten(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("hello there"), fakeoai.Text("continued"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		native := p.send(p.chat("run-native", "", "hi"))
		rs := p.importBatch(map[string]any{"source": "test", "conversations": []any{map[string]any{
			"idempotency_key": "k1", "messages": []any{
				map[string]any{"role": "user", "content": "hi"},
				map[string]any{"role": "assistant", "content": "hello there", "model": "fake-model"},
			}}}}, http.StatusOK)
		if len(rs) != 1 || rs[0].Status != "imported" || len(rs[0].MessageIDs) != 2 {
			t.Fatalf("import = %+v", rs)
		}
		imp := rs[0]
		for _, path := range []string{sessions + "%s", sessions + "%s/tree"} {
			n, i := strip(p.raw(fmt.Sprintf(path, native.session))), strip(p.raw(fmt.Sprintf(path, imp.SessionID)))
			if !reflect.DeepEqual(n, i) {
				nb, _ := json.Marshal(n)
				ib, _ := json.Marshal(i)
				t.Errorf("%s:\nwritten  %s\nimported %s", path, nb, ib)
			}
		}
		h := p.history(imp.SessionID)
		if h.Messages[0].ID != imp.MessageIDs[0] || h.Messages[1].ID != imp.MessageIDs[1] || h.Messages[1].ParentID != imp.MessageIDs[0] {
			t.Errorf("history ids %+v, want the message_ids %v in a chain", h.Messages, imp.MessageIDs)
		}
		ne, a := p.waitEntry(native.thread, native.session, func(e oldEntry) bool { return e.LatestRun != nil })
		ie, found := a.entry(imp.TreeID, imp.SessionID)
		if !found {
			t.Fatalf("the import is not listed: %+v", a.Activities)
		}
		nj, ij := strip(toAny(t, ne)), strip(toAny(t, ie))
		if !reflect.DeepEqual(nj, ij) {
			t.Errorf("activity entry:\nwritten  %+v\nimported %+v", nj, ij)
		}
		if ie.HasUnread || ie.Running {
			t.Errorf("an imported conversation is read and idle: %+v", ie)
		}
		cont := p.chat("run-after", imp.SessionID, "more")
		cont["threadId"] = imp.TreeID
		if r := p.send(cont); r.session != imp.SessionID {
			t.Fatalf("continued on %s, want %s", r.session, imp.SessionID)
		}
		if got := p.history(imp.SessionID).Messages; len(got) != 4 || got[2].ParentID != imp.MessageIDs[1] {
			t.Fatalf("continued history %+v", got)
		}
	})
}

// A conversation with a system message imports without it: its history
// is that of the same conversation without the system message.
func TestCompatImportSkipsSystemMessages(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		p.start()
		turn := []any{map[string]any{"role": "user", "content": "hi"},
			map[string]any{"role": "assistant", "content": "hello there", "model": "m"}}
		rs := p.importBatch(map[string]any{"source": "test", "conversations": []any{
			map[string]any{"idempotency_key": "with", "messages": append([]any{
				map[string]any{"role": "system", "content": "be terse"}}, turn...)},
			map[string]any{"idempotency_key": "without", "messages": turn},
		}}, http.StatusOK)
		if rs[0].Status != "imported" || rs[1].Status != "imported" || len(rs[0].MessageIDs) != 2 {
			t.Fatalf("imports = %+v", rs)
		}
		with, without := strip(p.raw(sessions+rs[0].SessionID)), strip(p.raw(sessions+rs[1].SessionID))
		if !reflect.DeepEqual(with, without) {
			a, _ := json.Marshal(with)
			b, _ := json.Marshal(without)
			t.Fatalf("history with a system message %s, without %s", a, b)
		}
	})
}

func toAny(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The route answers each conversation in its place: an append to the
// caller's own session, a repeat, a conflict, someone else's session and
// a malformed one; imports write no usage; the deployment's limit counts
// requests (old handler, repo and service tests end to end).
func TestCompatImportOutcomes(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("answer"))
		p := newCompatProcWith(t, db, Options{})
		p.start()
		p.configure(up)
		own := p.send(p.chat("run-own", "", "root"))
		msgs := func(texts ...string) []any {
			out := make([]any, len(texts))
			for i, s := range texts {
				out[i] = map[string]any{"role": "user", "content": s}
			}
			return out
		}
		conv := func(key, target string, m []any) map[string]any {
			c := map[string]any{"idempotency_key": key, "messages": m}
			if target != "" {
				c["target_session_id"] = target
			}
			return c
		}
		body := map[string]any{"source": "test", "conversations": []any{
			conv("append", own.session, msgs("one", "two")),
			conv("new", "", msgs("fresh")),
			conv("missing", "nosuchsession", msgs("x")),
			conv("bad", "", []any{map[string]any{"role": "tool", "content": "x", "tool_call_id": "c"}}),
		}}
		rs := p.importBatch(body, http.StatusOK)
		if rs[0].Status != "imported" || rs[0].SessionID != own.session || rs[0].TreeID != own.thread || len(rs[0].MessageIDs) != 2 {
			t.Errorf("append = %+v", rs[0])
		}
		if rs[1].Status != "imported" || rs[2].Error == nil || rs[2].Error.Code != "session_not_found" ||
			rs[3].Error == nil || rs[3].Error.Code != "invalid_conversation" {
			t.Errorf("results = %+v", rs)
		}
		h := p.history(own.session).Messages
		if len(h) != 4 || h[2].Content != "one" || h[3].Content != "two" || h[2].ParentID != h[1].ID {
			t.Errorf("appended history %+v", h)
		}
		again := p.importBatch(body, http.StatusOK)
		if again[0].Status != "duplicate" || fmt.Sprint(again[0].MessageIDs) != fmt.Sprint(rs[0].MessageIDs) || again[1].Status != "duplicate" {
			t.Errorf("repeat = %+v", again)
		}
		conflict := p.importBatch(map[string]any{"source": "test", "conversations": []any{conv("new", "", msgs("other"))}}, http.StatusOK)
		if conflict[0].Error == nil || conflict[0].Error.Code != "idempotency_conflict" {
			t.Errorf("conflict = %+v", conflict)
		}
		if n := countRows(t, db, "SELECT COUNT(*) FROM usage_records"); n != 1 {
			t.Errorf("usage rows = %d, want the one run's", n)
		}
	})
}

func countRows(t *testing.T, db store.DB, q string) int64 {
	t.Helper()
	var n int64
	if err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(q).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// The deployment's limit counts requests per owner, however many
// conversations each carries; past it the route is 429 and imports
// nothing.
func TestCompatImportRateLimit(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "compat-root")
		plan.Cfg.ImportsPerMinute = 2
		p := newCompatProcPlan(t, db, Options{}, plan)
		p.start()
		batch := func(key string) map[string]any {
			return map[string]any{"source": "test", "conversations": []any{
				map[string]any{"idempotency_key": key + "a", "messages": []any{map[string]any{"role": "user", "content": "x"}}},
				map[string]any{"idempotency_key": key + "b", "messages": []any{map[string]any{"role": "user", "content": "y"}}},
			}}
		}
		p.importBatch(batch("1"), http.StatusOK)
		p.importBatch(batch("2"), http.StatusOK)
		var body map[string]string
		p.call(http.MethodPost, "/api/v1/conversation-imports", batch("3"), http.StatusTooManyRequests, &body)
		if body["code"] != "rate_limited" {
			t.Fatalf("429 body = %v", body)
		}
		var a oldActivities
		p.call(http.MethodGet, activityPath, nil, http.StatusOK, &a)
		if len(a.Activities) != 4 {
			t.Fatalf("listed %d trees, want the 4 the allowed requests imported", len(a.Activities))
		}
	})
}
