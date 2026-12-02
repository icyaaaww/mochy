package sessions

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"testing"
	"time"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

var at = time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

// One branch's history in the old shape (old internal/service/chat.go
// GetSession): id and parent_id are Nos, a root has no parent_id; the
// answer's _message_uid is its node id (the stream messageId), the user's
// its client id; switcher options, created_at (commits-1#49), session,
// response_meta (finish reason and usage) and context_start; agent_name is read now, so a
// renamed agent shows its new name and a deleted one none (conversation
// row 56); a built-in agent has neither; an imported reply of an agent the
// owner was not given shows the name it recorded; the model is its catalog
// name.
func TestHistoryShape(t *testing.T) {
	w := newWorld(t)
	w.presets["p1"] = "Renamed"
	w.models = []modelapp.ModelEntry{{ID: "m1", Name: "Model One"}}
	user := node("n1", wire.RoleUser, "hi")
	user.ClientID = "c1"
	answer := node("n2", wire.RoleAssistant, "hello")
	answer.Origin = wire.Origin{Run: "r1", Agent: "p1", Mode: "agent", Model: "m1"}
	answer.Usage = &wire.TokenUsage{Input: 10, CacheRead: 4, Output: 3, Reasoning: 1, Total: 13}
	answer.FinishReason = "stop"
	answer.Timing = wire.ContentTiming{Body: wire.ContentSpan{Start: 1000, End: 2000}, Tools: map[string]wire.ContentSpan{"c": {Start: 3000, End: 3000, Previous: 2000}}}
	answer.Extras = wire.Extras{Origin: "openai:x"}
	gone := node("n3", wire.RoleAssistant, "again")
	gone.Origin = wire.Origin{Agent: "p-deleted", Mode: "agent", Model: "m-unknown"}
	foreign := node("n5", wire.RoleAssistant, "imported")
	foreign.Origin = wire.Origin{Agent: "agent_common", AgentName: "common", Mode: "agent"}
	builtin := node("n4", wire.RoleAssistant, "chat")
	builtin.Origin = wire.Origin{Agent: "builtin:chat", Mode: "chat", Model: "m1"}
	builtin.FinishReason = "length"
	sib := &convdomain.Siblings{Current: 1, Total: 2, Options: []convdomain.SiblingOption{{No: 2, Branch: "b1"}, {No: 9, Branch: "b2"}}}
	w.history = convdomain.History{ContextStart: 2, Rows: []convdomain.Row{
		{No: 1, Branch: "b1", At: at, Node: user},
		{No: 2, ParentNo: 1, Branch: "b1", At: at, Node: answer, Siblings: sib, StartsBranch: true},
		{No: 3, ParentNo: 2, Branch: "b1", At: at, Node: gone},
		{No: 4, ParentNo: 3, Branch: "b1", At: at, Node: builtin},
		{No: 5, ParentNo: 4, Branch: "b1", At: at, Node: foreign},
	}}
	var raw struct {
		Messages     []map[string]any `json:"messages"`
		ContextStart map[string]any   `json:"context_start"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 5 {
		t.Fatalf("GET = %d %v", code, raw)
	}
	u, a, g, b := raw.Messages[0], raw.Messages[1], raw.Messages[2], raw.Messages[3]
	if _, has := u["parent_id"]; has || u["id"] != 1.0 || u["role"] != "user" || u["content"] != "hi" || u["session"] != "b1" ||
		u["created_at"] != at.Format(time.RFC3339) || u["extra"].(map[string]any)["_message_uid"] != "c1" || u["branch"] != nil {
		t.Fatalf("user = %v", u)
	}
	extra := a["extra"].(map[string]any)
	if extra["_reply_run"] != "r1" || extra["_speaker_model"] != "Model One" {
		t.Fatalf("speaker metadata: %v", extra)
	}
	timing, err := json.Marshal(extra["_content_timing"])
	if err != nil {
		t.Fatal(err)
	}
	var restored wire.ContentTiming
	if err := json.Unmarshal(timing, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Body != answer.Timing.Body || !maps.Equal(restored.Tools, answer.Timing.Tools) {
		t.Fatalf("content timing: %s", timing)
	}
	meta := a["response_meta"].(map[string]any)
	usage := meta["usage"].(map[string]any)
	if meta["finish_reason"] != "stop" {
		t.Errorf("answer finish_reason = %v", meta["finish_reason"])
	}
	if m, _ := json.Marshal(b["response_meta"]); string(m) != `{"finish_reason":"length"}` {
		t.Errorf("response_meta without usage = %s", m)
	}
	if _, has := g["response_meta"]; has {
		t.Errorf("a node with neither has response_meta %v", g["response_meta"])
	}
	if a["parent_id"] != 1.0 || extra["_message_uid"] != "n2" || extra["mochy.origin"] != nil || a["agent_id"] != "p1" ||
		a["agent_name"] != "Renamed" || a["model"] != "Model One" || a["mode"] != "agent" || a["starts_branch"] != true ||
		usage["prompt_tokens"] != 10.0 || usage["completion_tokens"] != 3.0 || usage["total_tokens"] != 13.0 {
		t.Fatalf("answer = %v", a)
	}
	if br, _ := json.Marshal(a["branch"]); string(br) != `{"current":1,"options":[{"message_id":2,"session_id":"b1"},{"message_id":9,"session_id":"b2"}],"total":2}` {
		t.Fatalf("switcher = %s", br)
	}
	if _, named := g["agent_name"]; named || g["agent_id"] != "p-deleted" || g["model"] != "m-unknown" {
		t.Fatalf("deleted agent = %v", g)
	}
	if _, has := b["agent_id"]; has || b["mode"] != "chat" {
		t.Fatalf("built-in agent = %v", b)
	}
	// An imported reply of an agent the owner was not given shows the name
	// the old history showed, with no lookup.
	if f := raw.Messages[4]; f["agent_id"] != "agent_common" || f["agent_name"] != "common" {
		t.Fatalf("imported foreign agent = %v", f)
	}
	if raw.ContextStart["message_id"] != 2.0 || raw.ContextStart["message_uid"] != "n2" {
		t.Fatalf("context_start = %v", raw.ContextStart)
	}
	if w.listings != 1 || w.lookups != 2 {
		t.Fatalf("model lists %d, agent lookups %d: want each resolved once per request", w.listings, w.lookups)
	}
}

// An imported reply the old system kept without a uid (before it named
// replies) shows none, as the old history did: the client keys it by its
// id, so a uid the import made up would rename it. An imported tool
// result shows the uid the old one had (its ClientID); a native one has none.
func TestHistoryImportedUIDs(t *testing.T) {
	w := newWorld(t)
	call := node("n2", wire.RoleAssistant, "")
	call.Parts = wire.Parts{wire.ToolCall{CallID: "c1", Name: "Read", Args: "{}"}}
	result := wire.Node{ID: "m3", Role: wire.RoleTool, ClientID: "msg_r1", Parts: wire.Parts{wire.ToolResult{CallID: "c1", Content: "ok"}}}
	native := wire.Node{ID: "n4", Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "c2", Content: "ok"}}}
	call.Parts = append(call.Parts, wire.ToolCall{CallID: "c2", Name: "Read", Args: "{}"})
	w.history = convdomain.History{Rows: []convdomain.Row{
		{No: 1, Branch: "b1", At: at, Node: node(string(wire.UnnamedReply(1)), wire.RoleAssistant, "hello")},
		{No: 2, ParentNo: 1, Branch: "b1", At: at, Node: call},
		{No: 3, ParentNo: 2, Branch: "b1", At: at, Node: result},
		{No: 4, ParentNo: 3, Branch: "b1", At: at, Node: native},
	}}
	var raw struct {
		Messages []map[string]any `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 4 {
		t.Fatalf("GET = %d %v", code, raw)
	}
	if extra, has := raw.Messages[0]["extra"]; has {
		t.Fatalf("unnamed reply extra = %v", extra)
	}
	if extra, _ := raw.Messages[2]["extra"].(map[string]any); extra["_message_uid"] != "msg_r1" {
		t.Fatalf("imported tool result extra = %v", raw.Messages[2]["extra"])
	}
	if extra, has := raw.Messages[3]["extra"]; has {
		t.Fatalf("native tool result extra = %v", extra)
	}
}

// A reply held as output parts reads as the old history wrote such a
// reply: its text joined in content and its unsigned thinking in
// reasoning_content, the parts kept, so an old client shows both. A reply
// with an image shows its parts alone, as the old one did.
func TestHistoryOutputPartsBody(t *testing.T) {
	w := newWorld(t)
	chunks := node("n1", wire.RoleAssistant, "")
	chunks.Parts = wire.Parts{wire.Reasoning{Text: "think"}, wire.Text{Text: "ab"}, wire.Text{Text: "cd"}}
	signed := node("n2", wire.RoleAssistant, "")
	signed.Parts = wire.Parts{wire.Reasoning{Signature: "enc"}, wire.Text{Text: "answer"}}
	image := node("n3", wire.RoleAssistant, "")
	image.Parts = wire.Parts{wire.Text{Text: "here"}, wire.Image{Key: "o/img", Mime: "image/png"}}
	w.history = convdomain.History{Rows: []convdomain.Row{
		{No: 1, Branch: "b1", At: at, Node: chunks},
		{No: 2, ParentNo: 1, Branch: "b1", At: at, Node: signed},
		{No: 3, ParentNo: 2, Branch: "b1", At: at, Node: image},
	}}
	var raw struct {
		Messages []map[string]any `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 3 {
		t.Fatalf("GET = %d %v", code, raw)
	}
	parts := func(m map[string]any) int { ps, _ := m["assistant_output_multi_content"].([]any); return len(ps) }
	c, s, i := raw.Messages[0], raw.Messages[1], raw.Messages[2]
	if c["content"] != "abcd" || c["reasoning_content"] != "think" || parts(c) != 3 {
		t.Errorf("chunked reply %v", c)
	}
	if s["content"] != "answer" || s["reasoning_content"] != nil || parts(s) != 2 {
		t.Errorf("signed thinking %v", s)
	}
	if i["content"] != "" || i["reasoning_content"] != nil || parts(i) != 2 {
		t.Errorf("image reply %v", i)
	}
}

// A delivered inbox item's user node carries the tags the old delivery
// wrote (kit.QueuedMessage), read from the item its ClientID names; a
// task notice is kind task_notification; an item that cannot be read
// keeps the uid alone. A delivered node shows the model it was saved with.
func TestHistoryDeliveredTags(t *testing.T) {
	w := newWorld(t)
	w.models = []modelapp.ModelEntry{{ID: "m1", Name: "Model One"}}
	for seq, kind := range map[inboxdomain.Seq]inboxdomain.ItemKind{3: inboxdomain.Turn, 4: inboxdomain.TaskNotice} {
		c := inboxdomain.Content{Text: "x"}
		if kind == inboxdomain.TaskNotice {
			c.Notice = inboxdomain.Notice{Source: "background_task:x1", Status: "completed"}
		}
		it, err := inboxdomain.RestoreItem(inboxdomain.ItemSnapshot{ID: inboxdomain.ItemID("i" + string(rune('0'+seq))), Owner: owner,
			Branch: "b1", Kind: kind, Mode: inboxdomain.NextCall, Content: c, Key: "sub-1", Seq: seq,
			State: inboxdomain.StateClaimed, ClaimedBy: "r1", QueuedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		w.items[seq] = it
	}
	var rows []convdomain.Row
	for i, id := range []string{"inbox_3", "inbox_4", "inbox_5"} {
		n := node("n"+id, wire.RoleUser, "x")
		n.ClientID = id
		n.Origin.Model = "m1"
		rows = append(rows, convdomain.Row{No: int64(i + 1), Branch: "b1", Ref: convdomain.NodeRef{Branch: "b1", Seq: kernel.Seq(i + 1)}, At: at, Node: n})
	}
	w.history = convdomain.History{Rows: rows}
	var h struct {
		Messages []struct {
			Extra map[string]any `json:"extra"`
			Model string         `json:"model"`
		} `json:"messages"`
	}
	w.do(http.MethodGet, "/v1/sessions/b1", "", &h)
	if h.Messages[0].Model != "Model One" {
		t.Errorf("delivered model = %q, want Model One", h.Messages[0].Model)
	}
	want := []map[string]any{
		{"_message_uid": "inbox_3", "_inbox_id": 3.0, "_inbox_kind": "user_message", "_inbox_submission_id": "sub-1"},
		{"_message_uid": "inbox_4", "_inbox_id": 4.0, "_inbox_kind": "task_notification", "_inbox_submission_id": "sub-1"},
		{"_message_uid": "inbox_5"},
	}
	for i, m := range h.Messages {
		got, _ := json.Marshal(m.Extra)
		exp, _ := json.Marshal(want[i])
		if string(got) != string(exp) {
			t.Fatalf("message %d extra = %s, want %s", i, got, exp)
		}
	}
}

// The status of every route (old getSession and
// writeSessionMutationResult): an unknown, deleted, malformed or tree id
// is 404 (conversation row 20), another owner's branch 403, and nothing
// is changed for them; a store error is a 500 that hides its text.
func TestRouteStatuses(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		rowsErr, delErr          error
		want                     int
		msg                      string
	}{
		{"unknown", http.MethodGet, "/v1/sessions/b9", "", nil, nil, 404, "session not found"},
		{"tree id", http.MethodGet, "/v1/sessions/t1/tree", "", nil, nil, 404, "session not found"},
		{"malformed", http.MethodGet, "/v1/sessions/a:b/leaf", "", nil, nil, 404, "session not found"},
		{"foreign", http.MethodGet, "/v1/sessions/bx", "", nil, nil, 403, "forbidden"},
		{"deleted meanwhile", http.MethodGet, "/v1/sessions/b1", "", convdomain.ErrBranchDeleted, nil, 404, "session not found"},
		{"store down", http.MethodGet, "/v1/sessions/b1/tree", "", errors.New("db down"), nil, 500, "internal error"},
		{"pin foreign", http.MethodPatch, "/v1/sessions/bx", `{"pinned":true}`, nil, nil, 403, "forbidden"},
		{"pin tree id", http.MethodPatch, "/v1/sessions/t1", `{"pinned":true}`, nil, nil, 404, "session not found"},
		{"pin without pinned", http.MethodPatch, "/v1/sessions/b1", `{}`, nil, nil, 400, "pinned must be a boolean"},
		{"pin not a bool", http.MethodPatch, "/v1/sessions/b1", `{"pinned":"yes"}`, nil, nil, 400, "pinned must be a boolean"},
		{"delete foreign", http.MethodDelete, "/v1/sessions/bx", "", nil, nil, 403, "forbidden"},
		{"delete gone meanwhile", http.MethodDelete, "/v1/sessions/b1", "", nil, convdomain.ErrBranchNotFound, 404, "session not found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.rowsErr, w.delErr = c.rowsErr, c.delErr
			var body map[string]string
			if code := w.do(c.method, c.path, c.body, &body); code != c.want || body["error"] != c.msg {
				t.Fatalf("%s %s = %d %v, want %d %q", c.method, c.path, code, body, c.want, c.msg)
			}
			if len(w.pinned) != 0 || len(w.deleted) > 0 && c.delErr == nil {
				t.Fatalf("changed: pinned %v deleted %v", w.pinned, w.deleted)
			}
		})
	}
}

// Leaf opens the branch for {id} given the branches the caller's runs are
// writing: each active run's branch counts as running.
func TestLeafCountsActiveRuns(t *testing.T) {
	w := newWorld(t)
	w.leaf = "b1"
	w.active = []rundomain.Record{{Branch: "b1"}, {Branch: "b9"}}
	var leaf map[string]string
	if w.do(http.MethodGet, "/v1/sessions/b1/leaf", "", &leaf); leaf["session_id"] != "b1" {
		t.Fatalf("leaf = %v", leaf)
	}
	if want := map[kernel.BranchID]bool{"b1": true, "b9": true}; !maps.Equal(w.running, want) {
		t.Fatalf("running = %v, want %v", w.running, want)
	}
}

// Leaf answers {session_id}; pin sets the branch's pin; delete deletes
// it; tree answers every row in one response.
func TestRouteResults(t *testing.T) {
	w := newWorld(t)
	w.leaf = "b2"
	w.tree = []convdomain.Row{{No: 1, Branch: "b1", Node: node("n1", wire.RoleUser, "a")},
		{No: 2, Branch: "b2", Node: node("n2", wire.RoleUser, "b")}}
	var leaf map[string]string
	if w.do(http.MethodGet, "/v1/sessions/b1/leaf", "", &leaf); leaf["session_id"] != "b2" {
		t.Fatalf("leaf = %v", leaf)
	}
	var tree sessionResponse
	if w.do(http.MethodGet, "/v1/sessions/b1/tree", "", &tree); len(tree.Messages) != 2 || tree.Messages[1].Session != "b2" {
		t.Fatalf("tree = %+v", tree)
	}
	if code := w.do(http.MethodPatch, "/v1/sessions/b1", `{"pinned":true}`, nil); code != http.StatusNoContent || !w.pinned["b1"] {
		t.Fatalf("pin = %d %v", code, w.pinned)
	}
	if code := w.do(http.MethodDelete, "/v1/sessions/b2", "", nil); code != http.StatusNoContent || len(w.deleted) != 1 || w.deleted[0] != "b2" {
		t.Fatalf("delete = %d %v", code, w.deleted)
	}
}

// A stored image shows as the old history's {type: image_url, image: {url,
// mime_type, extra: {s3_key}}} (fe sessionInbox.test.ts:186), user and
// assistant alike; one that cannot be signed keeps its s3_key, no URL.
func TestHistoryImagesSigned(t *testing.T) {
	w := newWorld(t)
	w.unsignable = map[string]bool{"u/u1/images/uploaded/bad.png": true}
	user := wire.Node{ID: "n1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "look"},
		wire.Image{Key: "u/u1/images/uploaded/a.png", Mime: "image/png"},
		wire.Image{Key: "u/u1/images/uploaded/bad.png", Mime: "image/png"}}}
	answer := wire.Node{ID: "n2", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "drew"},
		wire.Image{Key: "u/u1/files/gen", Mime: "image/webp"}}}
	w.history = convdomain.History{Rows: []convdomain.Row{{No: 1, Branch: "b1", At: at, Node: user},
		{No: 2, ParentNo: 1, Branch: "b1", At: at, Node: answer}}}
	var raw struct {
		Messages []struct {
			Content string            `json:"content"`
			In      []json.RawMessage `json:"user_input_multi_content"`
			Out     []json.RawMessage `json:"assistant_output_multi_content"`
		} `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 2 {
		t.Fatalf("GET = %d %+v", code, raw)
	}
	if raw.Messages[0].Content != "look" {
		t.Errorf("user content = %q, want the text parts", raw.Messages[0].Content)
	}
	in, out := raw.Messages[0].In, raw.Messages[1].Out
	wantIn := []string{`{"type":"text","text":"look"}`,
		`{"type":"image_url","image":{"url":"https://signed/u1/u/u1/images/uploaded/a.png","mime_type":"image/png","extra":{"ref":"attachment:/n1/0","s3_key":"u/u1/images/uploaded/a.png"}}}`,
		`{"type":"image_url","image":{"mime_type":"image/png","extra":{"ref":"attachment:/n1/1","s3_key":"u/u1/images/uploaded/bad.png"}}}`}
	if len(in) != len(wantIn) {
		t.Fatalf("user parts = %s", in)
	}
	for i := range wantIn {
		if string(in[i]) != wantIn[i] {
			t.Errorf("user part %d = %s, want %s", i, in[i], wantIn[i])
		}
	}
	wantOut := `{"type":"image_url","image":{"url":"https://signed/u1/u/u1/files/gen","mime_type":"image/webp","extra":{"ref":"attachment:/n2/0","s3_key":"u/u1/files/gen"}}}`
	if len(out) != 2 || string(out[1]) != wantOut {
		t.Fatalf("assistant parts = %s, want image %s", out, wantOut)
	}

	// Desktop / single-node localfs returns relative /api/blob/... URLs, which
	// must be preserved verbatim with no mochy.blob_key leaked.
	w.signPrefix = "/api/blob/"
	raw = struct {
		Messages []struct {
			Content string            `json:"content"`
			In      []json.RawMessage `json:"user_input_multi_content"`
			Out     []json.RawMessage `json:"assistant_output_multi_content"`
		} `json:"messages"`
	}{}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 2 {
		t.Fatalf("GET localfs = %d %+v", code, raw)
	}
	wantLocalIn := `{"type":"image_url","image":{"url":"/api/blob/u/u1/images/uploaded/a.png","mime_type":"image/png","extra":{"ref":"attachment:/n1/0","s3_key":"u/u1/images/uploaded/a.png"}}}`
	wantLocalOut := `{"type":"image_url","image":{"url":"/api/blob/u/u1/files/gen","mime_type":"image/webp","extra":{"ref":"attachment:/n2/0","s3_key":"u/u1/files/gen"}}}`
	if string(raw.Messages[0].In[1]) != wantLocalIn || string(raw.Messages[1].Out[1]) != wantLocalOut {
		t.Fatalf("localfs parts = in:%s out:%s", raw.Messages[0].In[1], raw.Messages[1].Out[1])
	}
}

// Old SignForDisplay without a public presign endpoint (canSign false,
// s15 golden): a stored image carries its bytes as base64data and no URL;
// one that cannot be read, or a deployment with public URLs (nil bytes),
// shows its key and signed URL.
func TestHistoryImagesInline(t *testing.T) {
	w := newWorld(t)
	w.display = map[string][]byte{"u/u1/pixel.png": []byte("png!"), "u/u1/public.png": nil}
	user := wire.Node{ID: "n1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "look"},
		wire.Image{Key: "u/u1/pixel.png", Mime: "image/png"},
		wire.Image{Key: "u/u1/gone.png", Mime: "image/png"},
		wire.Image{Key: "u/u1/public.png", Mime: "image/png"}}}
	w.history = convdomain.History{Rows: []convdomain.Row{{No: 1, Branch: "b1", At: at, Node: user}}}
	var raw struct {
		Messages []struct {
			In []json.RawMessage `json:"user_input_multi_content"`
		} `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 1 {
		t.Fatalf("GET = %d %+v", code, raw)
	}
	want := []string{`{"type":"text","text":"look"}`,
		`{"type":"image_url","image":{"base64data":"cG5nIQ==","mime_type":"image/png","extra":{"ref":"attachment:/n1/0","s3_key":"u/u1/pixel.png"}}}`,
		`{"type":"image_url","image":{"url":"https://signed/u1/u/u1/gone.png","mime_type":"image/png","extra":{"ref":"attachment:/n1/1","s3_key":"u/u1/gone.png"}}}`,
		`{"type":"image_url","image":{"url":"https://signed/u1/u/u1/public.png","mime_type":"image/png","extra":{"ref":"attachment:/n1/2","s3_key":"u/u1/public.png"}}}`}
	in := raw.Messages[0].In
	if len(in) != len(want) {
		t.Fatalf("parts = %s", in)
	}
	for i := range want {
		if string(in[i]) != want[i] {
			t.Errorf("part %d = %s, want %s", i, in[i], want[i])
		}
	}
}

// Main #163: a round's thinking time reads back as the old
// extra._reasoning_ms, a JSON number of milliseconds (the old frontend
// requires a number); a round that recorded none has no such key.
func TestHistoryReasoningMs(t *testing.T) {
	w := newWorld(t)
	timed := node("n1", wire.RoleAssistant, "answer")
	timed.ReasoningMs = 2300
	untimed := node("n2", wire.RoleAssistant, "again")
	w.history = convdomain.History{Rows: []convdomain.Row{
		{No: 1, Branch: "b1", At: at, Node: timed},
		{No: 2, ParentNo: 1, Branch: "b1", At: at, Node: untimed},
	}}
	var raw struct {
		Messages []struct {
			Extra map[string]json.RawMessage `json:"extra"`
		} `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 2 {
		t.Fatalf("GET = %d %v", code, raw)
	}
	if got := string(raw.Messages[0].Extra["_reasoning_ms"]); got != "2300" {
		t.Fatalf("_reasoning_ms = %q, want the number 2300", got)
	}
	if _, has := raw.Messages[1].Extra["_reasoning_ms"]; has {
		t.Fatalf("an untimed round has _reasoning_ms: %v", raw.Messages[1].Extra)
	}
}

// The old history showed a result under the model of the reply that made
// the call. The result node keeps no model (the loop pins its origin as the
// run alone), so the history takes it from the reply.
func TestHistoryShowsAResultUnderTheModelOfItsReply(t *testing.T) {
	w := newWorld(t)
	reply := node("n1", wire.RoleAssistant, "")
	reply.Origin = wire.Origin{Upstream: "gpt-up"}
	reply.Parts = wire.Parts{wire.ToolCall{CallID: "c1", Name: "A", Args: "{}"}, wire.ToolCall{CallID: "c2", Name: "B", Args: "{}"}}
	first := wire.Node{ID: "n2", Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "c1", Content: "one"}}}
	second := wire.Node{ID: "n3", Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "c2", Content: "two"}}}
	w.history = convdomain.History{Rows: []convdomain.Row{
		{No: 1, Branch: "b1", At: at, Node: reply},
		{No: 2, ParentNo: 1, Branch: "b1", At: at, Node: first},
		{No: 3, ParentNo: 2, Branch: "b1", At: at, Node: second},
	}}
	var raw struct {
		Messages []struct {
			Model string `json:"model"`
		} `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 3 {
		t.Fatalf("GET = %d %v", code, raw)
	}
	for i, m := range raw.Messages[1:] {
		if m.Model != "gpt-up" {
			t.Errorf("result %d model = %q, want the reply's", i+1, m.Model)
		}
	}
}

// The old history showed each call under the stream index its provider
// gave it, and none for a call that had none. The history shows what the
// node stored: 0 stays 0, a number other than the call's place stays, and
// a call without one gets no index.
func TestHistoryShowsACallUnderItsStoredStreamIndex(t *testing.T) {
	w := newWorld(t)
	reply := node("n1", wire.RoleAssistant, "")
	zero, three := 0, 3
	reply.Parts = wire.Parts{
		wire.ToolCall{CallID: "c1", Name: "A", Args: "{}", Index: &zero},
		wire.ToolCall{CallID: "c2", Name: "B", Args: "{}", Index: &three},
		wire.ToolCall{CallID: "c3", Name: "C", Args: "{}"}}
	w.history = convdomain.History{Rows: []convdomain.Row{{No: 1, Branch: "b1", At: at, Node: reply}}}
	var raw struct {
		Messages []struct {
			ToolCalls []struct {
				ID    string `json:"id"`
				Index *int   `json:"index"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 1 {
		t.Fatalf("GET = %d %v", code, raw)
	}
	calls := raw.Messages[0].ToolCalls
	if len(calls) != 3 || calls[0].Index == nil || *calls[0].Index != 0 || calls[1].Index == nil || *calls[1].Index != 3 || calls[2].Index != nil {
		t.Errorf("call indexes = %+v, want 0, 3 and none", calls)
	}
}

func TestHistoryIncludesInstructionsHash(t *testing.T) {
	w := newWorld(t)
	w.history = convdomain.History{
		Rows:             []convdomain.Row{{No: 1, Branch: "b1", At: at, Node: node("n1", wire.RoleUser, "hi")}},
		InstructionsHash: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	}
	var got map[string]any
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &got); code != http.StatusOK {
		t.Fatalf("GET = %d %v", code, got)
	}
	if got["instructions_hash"] != w.history.InstructionsHash {
		t.Fatalf("instructions_hash = %v, want %q", got["instructions_hash"], w.history.InstructionsHash)
	}
	w.history.InstructionsHash = ""
	var omitted map[string]any
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &omitted); code != http.StatusOK {
		t.Fatalf("GET without hash = %d %v", code, omitted)
	}
	if _, present := omitted["instructions_hash"]; present {
		t.Fatalf("empty instructions_hash should be omitted, got %v", omitted)
	}
}
