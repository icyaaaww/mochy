package loop_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/agui"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
)

// admitInputs moves every pending item into history for r1, as its wake
// admission does, after own when set.
func (m *mem) admitInputs(own *wire.Node) {
	m.t.Helper()
	l := m.TakeLease()
	m.tx(func(ctx context.Context, tx store.Tx, li *actapp.Listing) error {
		items, err := inboxapp.ClaimIn(ctx, m.d.Inbox.Bind(tx, inboxapp.Listed{List: li}), m.branch, "r1", inboxdomain.Admission)
		if err != nil {
			return err
		}
		nodes, err := app.DeliveredNodes("r1", "", items)
		if own != nil {
			nodes = append([]wire.Node{*own}, nodes...)
		}
		if err == nil {
			_, err = m.stores().AppendAtHead(ctx, li, m.branch, l, nodes)
		}
		return err
	})
}

// delivered lists the item of each inbox_delivered a follower reads now.
func (h *harness) delivered() []string {
	var out []string
	for _, c := range h.mem.Chunks() {
		if c.Event.Type != agui.Custom || c.Event.Name != agui.InboxDeliveredName {
			continue
		}
		var e agui.InboxEntry
		b, _ := json.Marshal(c.Event.Value)
		if err := json.Unmarshal(b, &e); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, e.Item)
	}
	return out
}

// Items the run's admission moved into history are shown once each, as
// inbox_delivered, when its first round's stream opens; a gen
// that reopens that round shows them again in place of the voided ones,
// so a follower reads each once. The run's own message is not shown.
func TestAdmittedItemsDeliveredOnOpen(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{err: modelFailure{kind: agui.FailureInternal}}, turn{text: "done", stop: "stop"})
		h.mem.AddInput("a", 1)
		h.mem.AddInput("b", 2)
		own, err := app.OwnNode("own", "r1", "mine", nil)
		if err != nil {
			t.Fatal(err)
		}
		h.mem.admitInputs(&own)
		want := []string{string(h.mem.items["a"]), string(h.mem.items["b"])}
		// The first gen's model call fails: its first round never commits.
		h.mustDrive(app.Ended)
		if got := h.delivered(); !slices.Equal(got, want) {
			t.Fatalf("delivered after the first gen = %v, want %v", got, want)
		}
		h.mustDrive(app.Ended)
		if got := h.delivered(); !slices.Equal(got, want) {
			t.Fatalf("delivered after the takeover = %v, want %v once each", got, want)
		}
		if got := h.roles(); !slices.Contains(got, "user:mine") {
			t.Fatalf("path %v lacks the own message", got)
		}
	})
}

// The run's admitted message keeps the run at its first boundary: the
// injectors still lead it, once.
func TestAdmittedMessageStillLeads(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{text: "done", stop: "stop"})
		c := &countingReminders{}
		h.contrib = []inject.Contributor{c}
		own := wire.Node{ID: "own", Role: wire.RoleUser, Origin: wire.Origin{Run: "r1"},
			Parts: wire.Parts{wire.Text{Text: "mine"}}}
		h.mem.admitInputs(&own)
		h.mustDrive(app.Ended)
		if n := c.firsts.Load(); n != 1 {
			t.Fatalf("injectors called %d times, want 1", n)
		}
		if got := render(h.model.input(0)); !slices.Contains(got, "user:reminder r1") || !slices.Contains(got, "user:mine") {
			t.Fatalf("first request = %v, want the reminder and the own message", got)
		}
		if got := h.delivered(); len(got) != 0 {
			t.Fatalf("own message shown as delivered: %v", got)
		}
	})
}
