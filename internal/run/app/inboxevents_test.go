package app_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/agui"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
)

// customs lists the CUSTOM names and plain types of cs's data chunks, and
// "seal" for the seal, in stream order.
func customs(t *testing.T, cs []execdomain.Chunk) ([]string, map[string]json.RawMessage) {
	t.Helper()
	var out []string
	values := map[string]json.RawMessage{}
	for _, c := range cs {
		switch c.Kind {
		case execdomain.ChunkSeal:
			out = append(out, "seal")
		case execdomain.ChunkData:
			var ev agui.Event
			if err := json.Unmarshal(c.Payload, &ev); err != nil {
				t.Fatal(err)
			}
			name := string(ev.Type)
			if ev.Type == agui.Custom {
				name, values[ev.Name] = ev.Name, ev.Value
			}
			out = append(out, name)
		}
	}
	return out, values
}

// Port of TestInboxMidRunDeliveryFollowsToolResult: a turn queued while the
// run is busy is claimed at the next boundary after the tool result and the
// stream says so with inbox_delivered; the run's own first message, which
// admission wrote into history, is not a delivery. The delivered node
// carries ClientID inbox_<seq> and, as the old delivery saved it, the
// run's model; the own message has no model.
func TestClaimEmitsInboxDelivered(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		w.Model = "m1"
		open(t, d, w)
		c := writes(d)
		h, err := d.Stores.Conversation.ReadMessages(ctx, w.Branch)
		if ns := h.View.Nodes; err != nil || len(ns) != 1 || ns[0].Node.ClientID != "" || ns[0].Node.Origin.Model != "" {
			t.Fatalf("history %+v, %v; want the own message untagged", h.View.Nodes, err)
		}
		result, _ := json.Marshal(agui.Event{Type: agui.ToolCallResult, ToolCallID: "c1", Content: "out"})
		if _, err := d.Exec.EmitEvent(w.Ref.Lease, result); err != nil {
			t.Fatal(err)
		}
		q, err := d.Stores.Admit(ctx, queueOnly(w.Branch, w.Tree, "k-q", "h", "and this"))
		if err != nil || !q.Queued {
			t.Fatalf("queue = %+v, %v", q, err)
		}
		items := pending(t, d, w.Branch, inboxdomain.RoundBoundary)
		got, err := c.ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: items}, nil)
		if err != nil || len(got.Nodes) != 1 || got.Nodes[0].Origin.Model != "m1" {
			t.Fatalf("round claim %+v, %v; want the delivered node on model m1", got.Nodes, err)
		}
		names, values := customs(t, chunks(t, d, w))
		want := []string{string(agui.ToolCallResult), agui.InboxDeliveredName}
		if !slices.Equal(names, want) {
			t.Fatalf("stream %v, want %v", names, want)
		}
		var e agui.InboxEntry
		if err := json.Unmarshal(values[agui.InboxDeliveredName], &e); err != nil {
			t.Fatal(err)
		}
		if e.Item != q.Item || e.Kind != agui.InboxUserMessage || e.Key != "k-q" || e.MessageID != got.Nodes[0].ClientID ||
			e.MessageID != "inbox_"+itoa(e.Seq) {
			t.Fatalf("entry %+v, node client id %q", e, got.Nodes[0].ClientID)
		}
	})
}

// A stop by the user withdraws the queued turn with inbox_withdrawn in the
// ending Tx, before the seal. The attempt has opened its
// stream, as a running one has.
func TestUserStopEmitsInboxWithdrawnBeforeSeal(t *testing.T) {
	t.Parallel()
	twoProcs(t, time.Minute, func(t *testing.T, a, b fx) {
		w, in := claimed(t, a, "1", time.Minute)
		open(t, a, w)
		running(t, a, w, true)
		stopFrom(t, b, w, execdomain.UserStop)
		if err := a.Stores.EndRun(ctx, endPlan(t, a, w.Ref.Run, in.Lease, rundomain.Stopped())); err != nil {
			t.Fatal(err)
		}
		names, values := customs(t, chunks(t, a, w))
		i := slices.Index(names, agui.InboxWithdrawnName)
		if i < 0 || names[len(names)-1] != "seal" || i > len(names)-2 {
			t.Fatalf("stream %v, want inbox_withdrawn before the seal", names)
		}
		var es []agui.InboxEntry
		if err := json.Unmarshal(values[agui.InboxWithdrawnName], &es); err != nil {
			t.Fatal(err)
		}
		if len(es) != 1 || es[0].Key != "queued-turn" || es[0].Kind != agui.InboxUserMessage {
			t.Fatalf("withdrawn %+v, want the queued turn only", es)
		}
	})
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// lostCASOnce rolls back its first armed Tx with store.ErrSeqConflict after
// fn succeeds, as a cut that lost the stream CAS to a flush in flight.
type lostCASOnce struct {
	store.DB
	armed bool
}

func (db *lostCASOnce) InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error {
	if !db.armed {
		return db.DB.InTx(ctx, fn, opts...)
	}
	db.armed = false
	return db.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		return store.ErrSeqConflict
	}, opts...)
}

// A claim rerun after a lost stream CAS emits its inbox_delivered once: the
// first try's chunk was requeued, not dropped.
func TestClaimRetryEmitsInboxDeliveredOnce(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		open(t, d, w)
		if _, err := d.Stores.Admit(ctx, queueOnly(w.Branch, w.Tree, "k-q", "h", "and this")); err != nil {
			t.Fatal(err)
		}
		items := pending(t, d, w.Branch, inboxdomain.RoundBoundary)
		db := &lostCASOnce{DB: d.DB, armed: true}
		d.Tx = db
		if got, err := writes(d).ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: items}, nil); err != nil || len(got.Nodes) != 1 {
			t.Fatalf("round claim %+v, %v", got.Nodes, err)
		}
		if db.armed {
			t.Fatal("the claim Tx was not rerun")
		}
		names, _ := customs(t, chunks(t, d, w))
		if want := []string{agui.InboxDeliveredName}; !slices.Equal(names, want) {
			t.Fatalf("stream %v, want %v", names, want)
		}
	})
}
