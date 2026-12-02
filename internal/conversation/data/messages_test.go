package data_test

import (
	"context"
	"errors"
	"github.com/mochyai/mochy/internal/conversation/app"
	conversationdata "github.com/mochyai/mochy/internal/conversation/data"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"reflect"
	"testing"
)

type thought struct {
	Sig string `json:"sig"`
}

func (f *fixture) appendMessages(st *conversationdata.Store, b kernel.BranchID, expected kernel.Seq, lease *kernel.LeaseRef, nodes ...msg.Node) (kernel.Seq, error) {
	var head kernel.Seq
	err := f.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) (err error) {
		_, head, err = st.AppendMessages(ctx, tx, f.rec, b, expected, lease, nodes)
		return err
	})
	return head, err
}

// messagesOf is h's path converted with reg, as the loop converts it.
func messagesOf(t *testing.T, reg *wire.Registry, h app.History) []msg.Node {
	t.Helper()
	out := make([]msg.Node, len(h.View.Entries))
	for i, n := range h.View.Entries {
		m, err := msg.FromWire(reg, n.Entry.(wire.Node))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = m
	}
	return out
}

// testMessagesRoundTrip: messages appended with AppendMessages read back
// equal through ReadMessages; unregistered Extra keys are dropped and
// counted.
func testMessagesRoundTrip(t *testing.T, f *fixture) {
	reg := wire.NewRegistry()
	if err := reg.Register("thought", wire.JSONCodec[thought]()); err != nil {
		t.Fatal(err)
	}
	st := conversationdata.New(f.db, reg)
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	call := msg.ToolCall{ID: "c1", Type: "function", Function: msg.FunctionCall{Name: "Read", Arguments: `{"p":"a"}`}}
	want := []msg.Node{
		{ID: f.node("u1"), Meta: msg.NodeMeta{Kind: wire.RoleUser, Origin: wire.Origin{Run: "run"}},
			Msg: &msg.Message{Role: "user", Content: "read a"}},
		{ID: f.node("a1"), Meta: msg.NodeMeta{Kind: wire.RoleAssistant, Origin: wire.Origin{Run: "run"}},
			Msg: &msg.Message{Role: "assistant", ReasoningContent: "hmm", ToolCalls: []msg.ToolCall{call},
				Extra: map[string]any{msg.OriginKey: "anthropic:ch1", "thought": thought{"s1"}}}},
		{ID: f.node("t1"), Meta: msg.NodeMeta{Kind: wire.RoleTool, Origin: wire.Origin{Run: "run"}},
			Msg: &msg.Message{Role: "tool", Content: "contents", ToolCallID: "c1", ToolName: "Read"}},
		{ID: f.node("a2"), Meta: msg.NodeMeta{Kind: wire.RoleAssistant, Origin: wire.Origin{Run: "run"}},
			Msg: &msg.Message{Role: "assistant", Content: "done"}},
	}
	in := append([]msg.Node(nil), want...)
	withJunk := *want[3].Msg
	withJunk.Extra = map[string]any{"junk": 1}
	in[3].Msg = &withJunk
	head, err := f.appendMessages(st, root, 1, &lease, in...)
	if err != nil || head != 5 {
		t.Fatalf("AppendMessages: head %d, %v", head, err)
	}
	h, err := app.NewService(st.Bind, st).ReadMessages(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if h.View.Head != 5 || len(h.View.Entries) != len(want) || len(h.View.OpenCalls) != 0 {
		t.Fatalf("view: head %d, %d nodes, %d open", h.View.Head, len(h.View.Entries), len(h.View.OpenCalls))
	}
	got := messagesOf(t, reg, h)
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("message %d =\n%#v\nwant\n%#v", i, got[i].Msg, want[i].Msg)
		}
	}
	if reg.Dropped() != 1 {
		t.Errorf("Dropped = %d, want 1", reg.Dropped())
	}
}

// testMessagesAllOrNothing: one message that cannot be stored keeps the
// whole batch out.
func testMessagesAllOrNothing(t *testing.T, f *fixture) {
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	_, err := f.appendMessages(f.st, root, 1, &lease,
		msg.Node{ID: f.node("u1"), Msg: &msg.Message{Role: "user", Content: "ok"}},
		msg.Node{ID: f.node("s1"), Msg: &msg.Message{Role: "system", Content: "no"}})
	if !errors.Is(err, msg.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	if v := f.fold(t, root); v.Head != 1 || len(v.Entries) != 0 {
		t.Fatalf("after a failed batch: head %d, %d nodes", v.Head, len(v.Entries))
	}
}

// testUnknownVersion: a stored entry of a version newer than this build
// fails the read instead of being misread.
func testUnknownVersion(t *testing.T, f *fixture) {
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	if _, err := f.append(root, 1, &lease, user(f.node("u1"), "a")); err != nil {
		t.Fatal(err)
	}
	if err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec("UPDATE conv_log SET ver = 99 WHERE key = ? AND seq = 2", string(root))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.conv.ReadMessages(context.Background(), root); !errors.Is(err, wire.ErrUnknownEntryVersion) {
		t.Fatalf("err = %v, want ErrUnknownEntryVersion", err)
	}
}
