package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
)

const alice = "310492837465019283"

func msgRow(id int64, session string, parent int64, role string, d any) Message {
	m := Message{ID: id, Session: session, Role: role, Data: data(d), CreatedAt: at(int(id))}
	if parent != 0 {
		m.ParentID = &parent
	}
	return m
}

func text(role, content string) map[string]any {
	return map[string]any{"role": role, "content": content}
}

func convert(t *testing.T, v *v0, b blobs, s *sink) *converter {
	t.Helper()
	return &converter{owner: alice, src: v, blobs: b, images: images{s}, registry: wire.NewRegistry(), report: &Report{},
		ids: map[kernel.NodeID]bool{}}
}

// treeOf of a tree with a reply branch, a root edit and an empty fork:
// the root is the session forking nothing first; a session forks the
// parent of its first message, an empty one its parent_message_id, a
// root edit the tree's start; numbers and times are the old ones.
func TestTreeOfBranches(t *testing.T) {
	v := newV0()
	fork := int64(2)
	tr := Tree{ID: "tree_a", Title: "Hello", CreatedAt: at(0), SessionPins: true, Sessions: []Session{
		{ID: "session_edit", CreatedAt: at(5)},
		{ID: "session_root", CreatedAt: at(0), Pinned: true},
		{ID: "session_empty", CreatedAt: at(9), ParentMessageID: &fork},
		{ID: "session_reply", CreatedAt: at(3)},
	}}
	ms := []Message{
		msgRow(1, "session_root", 0, "user", text("user", "hi")),
		msgRow(2, "session_root", 1, "assistant", text("assistant", "hello")),
		msgRow(3, "session_reply", 1, "assistant", text("assistant", "hello again")),
		msgRow(5, "session_edit", 0, "user", text("user", "start over")),
	}
	got, err := convert(t, v, nil, newSink()).treeOf(context.Background(), tr, ms)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, b := range got.Branches {
		order = append(order, string(b.ID)+"@"+string(b.At))
	}
	if want := "session_root@ session_edit@ session_reply@m1 session_empty@v0r2"; strings.Join(order, " ") != want {
		t.Fatalf("branches %q, want %q", strings.Join(order, " "), want)
	}
	root := got.Branches[0]
	if !root.Pinned || len(root.Entries) != 2 || root.Entries[1].No != 2 || !root.Entries[1].At.Equal(at(2)) ||
		got.Title != "Hello" || got.Owner != alice || !got.CreatedAt.Equal(at(0)) {
		t.Fatalf("root %+v of %+v", root, got)
	}
	if len(got.Branches[3].Entries) != 0 || got.Branches[3].Pinned {
		t.Fatalf("empty fork %+v", got.Branches[3])
	}
}

// Shapes the old code could not have written fail the tree alone: a
// session whose messages do not chain, a fork point outside the tree, no
// root session.
func TestTreeOfRefusesBrokenShapes(t *testing.T) {
	outside := int64(99)
	five := int64(5)
	for name, c := range map[string]struct {
		ss []Session
		ms []Message
	}{
		"unchained": {[]Session{{ID: "session_a"}}, []Message{msgRow(1, "session_a", 0, "user", text("user", "a")),
			msgRow(3, "session_a", 2, "assistant", text("assistant", "b"))}},
		"fork outside": {[]Session{{ID: "session_a"}, {ID: "session_b", ParentMessageID: &outside}},
			[]Message{msgRow(1, "session_a", 0, "user", text("user", "a"))}},
		"no root":    {[]Session{{ID: "session_b", ParentMessageID: &outside}}, nil},
		"no session": {nil, nil},
		// A fork cycle: the old code forked at a message that already
		// existed, so it could not write this, and the session walked first
		// must not read its fork point as the tree's start.
		"fork cycle": {[]Session{{ID: "session_root"}, {ID: "session_b"}, {ID: "session_c"}},
			[]Message{msgRow(1, "session_root", 0, "user", text("user", "root")),
				msgRow(10, "session_b", 20, "user", text("user", "b")),
				msgRow(20, "session_c", 10, "assistant", text("assistant", "c"))}},
		// A fork point in a session the order puts later: its message number
		// is below the branch point of the session holding it, which the old
		// allocator never did.
		"fork point before it is walked": {[]Session{{ID: "session_root"}, {ID: "session_p"}, {ID: "session_c", ParentMessageID: &five}},
			[]Message{msgRow(50, "session_root", 0, "user", text("user", "root")),
				msgRow(100, "session_p", 50, "user", text("user", "p")),
				msgRow(5, "session_p", 100, "assistant", text("assistant", "p2"))}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := convert(t, newV0(), nil, newSink()).treeOf(context.Background(), Tree{ID: "tree_x", Sessions: c.ss}, c.ms)
			if !errors.Is(err, ErrTreeShape) {
				t.Fatalf("err %v, want ErrTreeShape", err)
			}
		})
	}
}

func call(id string) map[string]any {
	return map[string]any{"id": id, "type": "function", "function": map[string]any{"name": "Read", "arguments": "{}"}}
}

// A call left without a result before the next message gets the result
// the old system sent the model for it, numbered below every old message
// so the branch still ends where it did; a call open at a branch's tail
// stays open; a fork at an open point carries the open call and closes it
// before its own first message.
func TestTreeOfClosesCallsLeftOpen(t *testing.T) {
	tr := Tree{ID: "tree_a", Sessions: []Session{{ID: "session_a", CreatedAt: at(0)}, {ID: "session_b", CreatedAt: at(1)}}}
	ms := []Message{
		msgRow(1, "session_a", 0, "user", text("user", "read it")),
		msgRow(2, "session_a", 1, "assistant", map[string]any{"role": "assistant", "tool_calls": []any{call("c1"), call("c2")}}),
		msgRow(3, "session_a", 2, "tool", map[string]any{"role": "tool", "content": "done", "tool_call_id": "c1"}),
		msgRow(4, "session_a", 3, "user", text("user", "never mind")),
		msgRow(5, "session_a", 4, "assistant", map[string]any{"role": "assistant", "tool_calls": []any{call("c3")}}),
		msgRow(6, "session_b", 3, "user", text("user", "elsewhere")),
	}
	c := convert(t, newV0(), nil, newSink())
	got, err := c.treeOf(context.Background(), tr, ms)
	if err != nil {
		t.Fatal(err)
	}
	a := got.Branches[0].Entries
	if len(a) != 6 {
		t.Fatalf("branch a has %d entries", len(a))
	}
	r, _ := a[3].Node.Parts[0].(wire.ToolResult)
	if a[3].Node.Role != wire.RoleTool || r.CallID != "c2" || r.Status != wire.ToolInterrupted || r.Content != textAborted ||
		a[3].No >= 0 || !a[3].At.Equal(at(4)) || a[4].No != 4 {
		t.Fatalf("closing entry %+v then %+v", a[3], a[4])
	}
	if a[5].No != 5 || len(calls(a[5].Node)) != 1 {
		t.Fatalf("tail %+v", a[5])
	}
	b := got.Branches[1].Entries
	if got.Branches[1].At != "m3" || len(b) != 2 || b[0].Node.Role != wire.RoleTool || b[1].No != 6 || b[0].No == a[3].No {
		t.Fatalf("fork at the open point %+v", got.Branches[1])
	}
	if c.report.AbortedCalls != 2 {
		t.Fatalf("aborted %d", c.report.AbortedCalls)
	}
	bad := append(ms[:3:3], msgRow(4, "session_a", 3, "tool", map[string]any{"role": "tool", "content": "x", "tool_call_id": "nope"}))
	if _, err := convert(t, newV0(), nil, newSink()).treeOf(context.Background(), Tree{ID: "tree_b", Sessions: tr.Sessions[:1]}, bad); !errors.Is(err, ErrTreeShape) {
		t.Fatalf("a result of no open call: %v", err)
	}
}

// Before branches had their own pin, the tree's pin moves to the session
// holding its newest message, as the old backfill moved it.
func TestTreeOfTreePin(t *testing.T) {
	tr := Tree{ID: "tree_a", Pinned: true, Sessions: []Session{{ID: "session_a", CreatedAt: at(0)}, {ID: "session_b", CreatedAt: at(1)}}}
	ms := []Message{msgRow(1, "session_a", 0, "user", text("user", "a")), msgRow(2, "session_b", 1, "assistant", text("assistant", "b")),
		msgRow(3, "session_a", 1, "assistant", text("assistant", "c"))}
	got, err := convert(t, newV0(), nil, newSink()).treeOf(context.Background(), tr, ms)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Branches[0].Pinned || got.Branches[1].Pinned {
		t.Fatalf("pins %v %v", got.Branches[0].Pinned, got.Branches[1].Pinned)
	}
	tr.Pinned = false
	got, _ = convert(t, newV0(), nil, newSink()).treeOf(context.Background(), tr, ms)
	if got.Branches[0].Pinned || got.Branches[1].Pinned {
		t.Fatal("an unpinned tree pins a branch")
	}
}

// A system message is not history; a branch forking at it forks where it
// stood, and a sub-agent's tree is listed as spawned from its parent.
func TestTreeOfSkipsSystemAndMarksSubAgent(t *testing.T) {
	tr := Tree{ID: "tree_a", Sessions: []Session{
		{ID: "session_a", CreatedAt: at(0), Origin: "agent", ParentTree: "tree_p", ParentSession: "session_p", RootTree: "tree_p",
			SpawnDepth: 1, SpawnToolCall: "call_9", SpawnAgentName: "helper", Task: "look"},
		{ID: "session_b", CreatedAt: at(1)}}}
	ms := []Message{msgRow(1, "session_a", 0, "user", text("user", "a")), msgRow(2, "session_a", 1, "system", text("system", "sys")),
		msgRow(3, "session_b", 2, "assistant", text("assistant", "b"))}
	c := convert(t, newV0(), nil, newSink())
	got, err := c.treeOf(context.Background(), tr, ms)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Branches[0].Entries) != 1 || got.Branches[1].At != "m1" || c.report.Skipped != 1 {
		t.Fatalf("branches %+v", got.Branches)
	}
	if sp := got.Spawn; sp == nil || sp.ParentBranch != "session_p" || sp.Task != "look" || sp.Depth != 1 || sp.AgentName != "helper" {
		t.Fatalf("spawn %+v", got.Spawn)
	}
}

// A session's latest compaction in the shape the old code wrote becomes a
// segment after the session's tail then, standing in for the path before
// the first message kept; its summary loses the old handoff line. Any
// other shape, or a cut that is not a closed point, keeps the whole
// history.
func TestTreeOfCompaction(t *testing.T) {
	ms := []Message{msgRow(1, "session_a", 0, "user", text("user", "a")), msgRow(2, "session_a", 1, "assistant", text("assistant", "b")),
		msgRow(3, "session_a", 2, "user", text("user", "c")), msgRow(4, "session_a", 3, "assistant", text("assistant", "d")),
		msgRow(5, "session_a", 4, "user", text("user", "e"))}
	tr := Tree{ID: "tree_a", Sessions: []Session{{ID: "session_a"}}}
	summary := data(map[string]any{"role": "user", "content": handoffLead + "they talked"})
	for name, c := range map[string]struct {
		comp *Compaction
		want int // entries
		upTo kernel.NodeID
	}{
		"canonical": {&Compaction{Segments: data([]any{map[string]any{"type": "artifact", "artifact_id": 7},
			map[string]any{"type": "raw", "lo": 4, "hi": 4}}), HighWater: 4, Artifacts: map[int64]json.RawMessage{7: summary}}, 6, "m3"},
		"other shape": {&Compaction{Segments: data([]any{map[string]any{"type": "raw", "lo": 1}}), HighWater: 4}, 5, ""},
		"no artifact": {&Compaction{Segments: data([]any{map[string]any{"type": "artifact", "artifact_id": 8},
			map[string]any{"type": "raw", "lo": 4}}), HighWater: 4, Artifacts: map[int64]json.RawMessage{}}, 5, ""},
	} {
		t.Run(name, func(t *testing.T) {
			v := newV0()
			v.compactions["session_a"] = c.comp
			cv := convert(t, v, nil, newSink())
			got, err := cv.treeOf(context.Background(), tr, ms)
			if err != nil {
				t.Fatal(err)
			}
			es := got.Branches[0].Entries
			if len(es) != c.want {
				t.Fatalf("%d entries", len(es))
			}
			if c.upTo != "" && (es[4].UpTo != c.upTo || es[4].Summary != "they talked" || es[5].No != 5) {
				t.Fatalf("segment %+v", es[4])
			}
			if c.upTo == "" && cv.report.Uncompacted != 1 {
				t.Fatalf("uncompacted %d", cv.report.Uncompacted)
			}
		})
	}
}

// node maps the old message_data: a hidden user message is an injection;
// the history extras become the node's fields; an assistant reply keeps
// its uid as its id, a user message and a tool result as its client id;
// every message shows the model column it had (Upstream);
// usage and the finish reason come from response_meta; the old system's
// own extras are dropped.
func TestNodeFields(t *testing.T) {
	c := convert(t, newV0(), nil, newSink())
	reply := Message{ID: 7, Role: "assistant", Model: "up-model", AgentID: "agent_x", Data: data(map[string]any{
		"role": "assistant", "content": "hi", "reasoning_content": "hm",
		"extra":         map[string]any{"_message_uid": "msg_1", "_reasoning_ms": 1200.0, "_incomplete": true, "_superseded": true, "_eino_msg_id": "x"},
		"response_meta": map[string]any{"finish_reason": "length", "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 3, "total_tokens": 13, "prompt_token_details": map[string]any{"cached_tokens": 4, "cache_write_tokens": 2}}},
	})}
	n, err := c.node(context.Background(), reply)
	if err != nil {
		t.Fatal(err)
	}
	if n.ID != "msg_1" || n.ReasoningMs != 1200 || !n.Incomplete || !n.Superseded || n.FinishReason != "length" || n.Origin.Mode != "agent" ||
		n.Origin.Agent != "agent_x" || n.Origin.Upstream != "up-model" || n.Usage == nil || n.Usage.CacheRead != 4 ||
		n.Usage.CacheWrite != 2 || n.Usage.Total != 13 || len(n.Extras.Values) != 0 {
		t.Fatalf("reply %+v", n)
	}
	again, _ := c.node(context.Background(), Message{ID: 8, Role: "assistant", Data: reply.Data})
	if again.ID != "m8" {
		t.Fatalf("a taken uid: %q", again.ID)
	}
	unnamed, _ := c.node(context.Background(), Message{ID: 12, Role: "assistant", Data: data(text("assistant", "old"))})
	if unnamed.ID != msg.UnnamedReply(12) || !msg.IsUnnamedReply(unnamed.ID) || msg.IsUnnamedReply("msg_1") {
		t.Fatalf("a reply without a uid: %q", unnamed.ID)
	}
	user, _ := c.node(context.Background(), Message{ID: 9, Role: "user", Model: "up-model", Data: data(map[string]any{"role": "user", "content": "q",
		"extra": map[string]any{"_message_uid": "client-9"}})})
	if user.ID != "m9" || user.ClientID != "client-9" || user.Role != wire.RoleUser || user.Origin.Upstream != "up-model" {
		t.Fatalf("user %+v", user)
	}
	hidden, _ := c.node(context.Background(), Message{ID: 10, Role: "user", Data: data(map[string]any{"role": "user",
		"content": "memory", "extra": map[string]any{"hidden": true, "todo_reminder": true, "_message_uid": "x"}})})
	if hidden.Role != wire.RoleInjection || hidden.ClientID != "" {
		t.Fatalf("hidden %+v", hidden)
	}
	tool, _ := c.node(context.Background(), Message{ID: 11, Role: "tool", Data: data(map[string]any{"role": "tool", "content": "r",
		"tool_call_id": "c1", "tool_name": "Read", "extra": map[string]any{"_display": map[string]any{"tool_output": "x"}}})})
	if string(tool.Display) != `{"tool_output":"x"}` || tool.ClientID != "" {
		t.Fatalf("tool %+v", tool)
	}
	named, _ := c.node(context.Background(), Message{ID: 13, Role: "tool", Model: "up-model", Data: data(map[string]any{"role": "tool", "content": "r",
		"tool_call_id": "c1", "extra": map[string]any{"_message_uid": "msg_r1"}})})
	if named.ID != "m13" || named.ClientID != "msg_r1" || named.Origin.Upstream != "up-model" {
		t.Fatalf("a tool result's uid: %+v", named)
	}
	if _, err := c.node(context.Background(), Message{ID: 12, Role: "system", Data: data(text("system", "s"))}); !errors.Is(err, errSkipped) {
		t.Fatalf("system: %v", err)
	}
}

// A reply keeps the name the old history joined for its agent only when
// the agent is not one imported as the owner's: those the history reads
// now (a rename shows); another user's or an ownerless one (the old debug
// agent) keeps the name it showed, which nothing can change. A
// reply with no agent, or the old unsaved one, has no name.
func TestNodeAgentName(t *testing.T) {
	c := convert(t, newV0(), nil, newSink())
	c.own = map[string]bool{"agent_mine": true}
	for _, tc := range []struct {
		agent, name, want string
	}{
		{"agent_mine", "Mine", ""},
		{"agent_common", "common", "common"},
		{"agent_gone", "", ""},
		{"", "", ""},
		{"temporary", "", ""},
	} {
		n, err := c.node(context.Background(), Message{ID: 20, Role: "assistant", AgentID: tc.agent, AgentName: tc.name,
			Data: data(text("assistant", "hi"))})
		if err != nil || n.Origin.AgentName != tc.want {
			t.Errorf("agent %q (%q): name %q, want %q (%v)", tc.agent, tc.name, n.Origin.AgentName, tc.want, err)
		}
	}
}

// Images: inline bytes are stored, an image stored by key is copied from
// the old store, one neither holds is a text note; a user message's text
// and parts become parts alone.
func TestNodeImages(t *testing.T) {
	s := newSink()
	b := blobs{"u/310492837465019283/images/uploaded/a.png": []byte("png-a")}
	c := convert(t, newV0(), b, s)
	inline := "cG5nLWI="
	n, err := c.node(context.Background(), Message{ID: 1, Role: "user", Data: data(map[string]any{"role": "user", "content": "look",
		"user_input_multi_content": []any{
			map[string]any{"type": "image_url", "image": map[string]any{"base64data": inline, "mime_type": "image/png"}},
			map[string]any{"type": "image_url", "image": map[string]any{"mime_type": "image/png", "extra": map[string]any{"s3_key": "u/310492837465019283/images/uploaded/a.png"}}},
			map[string]any{"type": "image_url", "image": map[string]any{"mime_type": "image/png", "extra": map[string]any{"s3_key": "u/gone.png"}}},
			map[string]any{"type": "image_url", "image": map[string]any{"url": "https://example.com/x.png"}},
		}})})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, p := range n.Parts {
		switch p := p.(type) {
		case wire.Text:
			kinds = append(kinds, "text:"+p.Text)
		case wire.Image:
			kinds = append(kinds, "image:"+p.Key)
		}
	}
	want := "text:look image:img1 image:img2 text:" + missingImage + " text:" + missingImage
	if strings.Join(kinds, " ") != want || string(s.images[0]) != "png-b" || string(s.images[1]) != "png-a" ||
		c.report.Images != 2 || c.report.MissingImages != 2 {
		t.Fatalf("parts %q (images %q, report %+v)", strings.Join(kinds, " "), s.images, c.report)
	}
	gen, err := c.node(context.Background(), Message{ID: 2, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"assistant_output_multi_content": []any{map[string]any{"type": "image_url", "image": map[string]any{"base64data": inline, "mime_type": "image/png"}}}})})
	if err != nil || len(gen.Parts) != 1 {
		t.Fatalf("generated image %+v, %v", gen, err)
	}
	if img, ok := gen.Parts[0].(wire.Image); !ok || img.Key != "img3" {
		t.Fatalf("generated image part %+v", gen.Parts[0])
	}
}

// An old reply kept its text twice when the stream sent it both ways: as
// content and again as output parts (Gemini's chunks, each with its
// signature), or as content beside reasoning-only parts (the Responses
// API's, reasoning_content repeating their text). The reply holds each
// once: the parts, its text after the reasoning.
func TestNodeOutputPartsAndContent(t *testing.T) {
	c := convert(t, newV0(), nil, newSink())
	sig := map[string]any{"gemini_thought_signature": "s1"}
	gemini, err := c.node(context.Background(), Message{ID: 1, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"content": "ab", "assistant_output_multi_content": []any{map[string]any{"type": "text", "text": "a", "extra": sig},
			map[string]any{"type": "text", "text": "b"}}})})
	if err != nil {
		t.Fatal(err)
	}
	if got := partsOf(gemini); got != "text:a text:b" {
		t.Fatalf("gemini parts %q", got)
	}
	responses, err := c.node(context.Background(), Message{ID: 2, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"content": "answer", "reasoning_content": "r1r2", "assistant_output_multi_content": []any{
			map[string]any{"type": "reasoning", "reasoning": map[string]any{"text": "r1"}},
			map[string]any{"type": "reasoning", "reasoning": map[string]any{"text": "r2"}}}})})
	if err != nil {
		t.Fatal(err)
	}
	if got := partsOf(responses); got != "reasoning:r1 reasoning:r2 text:answer" {
		t.Fatalf("responses parts %q", got)
	}
	signed, err := c.node(context.Background(), Message{ID: 3, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"content": "answer", "assistant_output_multi_content": []any{
			map[string]any{"type": "reasoning", "reasoning": map[string]any{"signature": "enc"}}}})})
	if err != nil {
		t.Fatal(err)
	}
	if got := partsOf(signed); got != "reasoning:+enc text:answer" {
		t.Fatalf("signed reasoning parts %q", got)
	}
	if _, err := c.node(context.Background(), Message{ID: 4, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"content": "other", "assistant_output_multi_content": []any{map[string]any{"type": "text", "text": "a"}}})}); !errors.Is(err, ErrTreeShape) {
		t.Fatalf("content and parts that disagree: %v", err)
	}
}

func partsOf(n wire.Node) string {
	var out []string
	for _, p := range n.Parts {
		switch p := p.(type) {
		case wire.Text:
			out = append(out, "text:"+p.Text)
		case wire.Reasoning:
			s := "reasoning:" + p.Text
			if p.Signature != "" {
				s += "+" + p.Signature
			}
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// The provider extras an old reply kept are the registered ones, a
// Claude thinking signature too (eino names it with a leading _), stored
// as this server stores them: decoded by the registered codec from the old JSON (a
// Gemini signature was base64 there, as encoding/json writes bytes); one
// the codec cannot read fails the tree. The old calls kept their Gemini
// signatures on themselves; they go on the reply by call id, where this server
// keeps them.
func TestNodeProviderExtras(t *testing.T) {
	c := convert(t, newV0(), nil, newSink())
	for k, codec := range map[string]wire.Codec{"gemini_thought_signature": wire.JSONCodec[[]byte](),
		"_eino_claude_thinking_signature": wire.JSONCodec[string]()} {
		if err := c.registry.Register(k, codec); err != nil {
			t.Fatal(err)
		}
	}
	n, err := c.node(context.Background(), Message{ID: 1, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"content": "hi", "reasoning_content": "hm", "extra": map[string]any{"gemini_thought_signature": "c2ln",
			"_eino_claude_thinking_signature": "sig", "reasoning-content": "dropped", "_message_uid": "msg_1"}})})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(n.Extras.Values["gemini_thought_signature"]); got != `"c2ln"` ||
		string(n.Extras.Values["_eino_claude_thinking_signature"]) != `"sig"` || len(n.Extras.Values) != 2 {
		t.Fatalf("extras %v", n.Extras.Values)
	}
	if err := c.registry.Register("gemini_call_signatures", wire.JSONCodec[map[string][]byte]()); err != nil {
		t.Fatal(err)
	}
	signedCall := call("c1")
	signedCall["extra"] = map[string]any{"gemini_thought_signature": "c2ln", "openai-item-id": "fc_1"}
	calls, err := c.node(context.Background(), Message{ID: 3, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"tool_calls": []any{signedCall, call("c2")}})})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(calls.Extras.Values["gemini_call_signatures"]); got != `{"c1":"c2ln"}` || len(calls.Extras.Values) != 1 {
		t.Fatalf("call signatures %v", calls.Extras.Values)
	}
	if _, err := c.node(context.Background(), Message{ID: 2, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"content": "hi", "extra": map[string]any{"gemini_thought_signature": 7}})}); !errors.Is(err, ErrTreeShape) {
		t.Fatalf("an unreadable extra: %v", err)
	}
}

// An old Gemini image reply kept each output part's signature on the part:
// they go on the reply in part order, null for an unsigned part, as this server
// keeps them, and the parts lose theirs. OpenRouter's reasoning details,
// a message extra, are kept as they are.
func TestNodePartSignatures(t *testing.T) {
	c := convert(t, newV0(), nil, newSink())
	for k, codec := range map[string]wire.Codec{"gemini_part_signatures": wire.JSONCodec[[][]byte](),
		"openrouter_reasoning_details": wire.JSONCodec[[]any]()} {
		if err := c.registry.Register(k, codec); err != nil {
			t.Fatal(err)
		}
	}
	n, err := c.node(context.Background(), Message{ID: 1, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"assistant_output_multi_content": []any{
			map[string]any{"type": "reasoning", "reasoning": map[string]any{"text": "hm"}},
			map[string]any{"type": "text", "text": "Here it is.", "extra": map[string]any{"gemini_thought_signature": "YQ=="}},
			map[string]any{"type": "text", "text": " Enjoy."},
			map[string]any{"type": "text", "text": " Last.", "extra": map[string]any{"gemini_thought_signature": "Yg=="}}},
		"extra": map[string]any{"openrouter_reasoning_details": []any{map[string]any{"type": "reasoning.text", "signature": "c2ln"}}}})})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(n.Extras.Values["gemini_part_signatures"]); got != `["YQ==",null,"Yg=="]` {
		t.Fatalf("part signatures %s; extras %v", got, n.Extras.Values)
	}
	if got := string(n.Extras.Values["openrouter_reasoning_details"]); got != `[{"signature":"c2ln","type":"reasoning.text"}]` {
		t.Fatalf("reasoning details %s", got)
	}
}

// An old call's stream index is imported as stored: 0 stays 0, a number
// other than the call's place stays, and a call the old history gave none
// stays without one.
func TestNodeKeepsACallsStoredStreamIndex(t *testing.T) {
	c := convert(t, newV0(), nil, newSink())
	first, second := call("c1"), call("c2")
	first["index"], second["index"] = 0, 4
	n, err := c.node(context.Background(), Message{ID: 1, Role: "assistant", Data: data(map[string]any{"role": "assistant",
		"tool_calls": []any{first, second, call("c3")}})})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range n.Parts {
		tc, ok := p.(wire.ToolCall)
		if !ok {
			t.Fatalf("part %T, want a call", p)
		}
		if tc.Index == nil {
			got = append(got, tc.CallID+":none")
		} else {
			got = append(got, fmt.Sprintf("%s:%d", tc.CallID, *tc.Index))
		}
	}
	if want := []string{"c1:0", "c2:4", "c3:none"}; !slices.Equal(got, want) {
		t.Fatalf("imported call indexes = %v, want %v", got, want)
	}
}
