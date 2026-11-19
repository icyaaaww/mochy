package domain

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

func committed(es ...wire.Entry) []wire.Committed {
	out := make([]wire.Committed, len(es))
	for i, e := range es {
		out[i] = wire.Committed{Entry: e}
	}
	return out
}

// Conversation rows 17 and 37: the first visible user turn with text names
// an untitled tree, 15 runes plus "...".
func TestAutoTitle(t *testing.T) {
	notice := text("n", "task finished")
	notice.Display = json.RawMessage(`{"system_reminder":true,"source":"task","status":"done"}`)
	cases := []struct {
		name string
		cs   []wire.Committed
		want string
		ok   bool
	}{
		{"short", committed(text("u", "你好")), "你好", true},
		{"15 runes kept", committed(text("u", "一二三四五六七八九十一二三四五")), "一二三四五六七八九十一二三四五", true},
		{"16 runes cut", committed(text("u", "一二三四五六七八九十一二三四五六")), "一二三四五六七八九十一二三四五...", true},
		{"hidden first", committed(inj("h"), text("u", "real")), "real", true},
		{"only hidden", committed(inj("h")), "", false},
		{"notice is not a turn", committed(notice), "", false},
		{"empty user skipped", committed(wire.Node{ID: "e", Role: wire.RoleUser}, text("u", "next")), "next", true},
		{"assistant only", committed(asst("a", "hello")), "", false},
	}
	for _, c := range cases {
		got, ok := AutoTitle(c.cs)
		if ok != c.ok || got.Text != c.want || (ok && got.Source != wire.TitleAuto) {
			t.Errorf("%s: %+v %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// MessageCommitted carries each node's No, the responder of a visible
// assistant reply and whether a user node is a turn.
func TestMessageFactResponderAndTurn(t *testing.T) {
	notice := text("n", "done")
	notice.Display = json.RawMessage(`{"system_reminder":true}`)
	agent := asst("a1", "x")
	agent.Origin = wire.Origin{Run: "r", Agent: "writer", Mode: "agent"}
	chat := asst("a2", "y")
	chat.Origin = wire.Origin{Run: "r", Mode: "chat", Model: "m1"}
	bare := asst("a3", "z")
	_, v := NewRootLog("o", "t", "a")
	_, _, facts, err := v.AppendNumbered(1, lease("a"), []wire.Entry{text("u", "q"), notice, inj("h"), agent, chat, bare},
		nil, []int64{10, 11, 12, 13, 14, 15})
	if err != nil {
		t.Fatal(err)
	}
	nodes := facts[0].(wire.MessageCommitted).Nodes
	type want struct {
		no   int64
		turn bool
		resp *wire.Responder
	}
	wants := []want{{10, true, nil}, {11, false, nil}, {12, false, nil},
		{13, false, &wire.Responder{Agent: "writer", Mode: "agent"}},
		{14, false, &wire.Responder{Mode: "chat", Model: "m1"}}, {15, false, nil}}
	for i, w := range wants {
		n := nodes[i]
		if n.No != w.no || n.Turn != w.turn || (n.Responder == nil) != (w.resp == nil) ||
			(w.resp != nil && *n.Responder != *w.resp) {
			t.Errorf("node %s: %+v resp %+v, want %+v", n.Node, n, n.Responder, w)
		}
	}
}
