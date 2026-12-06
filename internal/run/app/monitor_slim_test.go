package app_test

import (
	"context"
	"strings"
	"testing"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
)

// End-to-end DB check of segment-scoped monitor slimming using O(20)
// RecentSegmentEntries (admission path) and ClaimPlan.SeenMonitors (boundary path):
//  1. 1st fire in a segment emits full <monitor-task>.
//  2. 2nd fire in the same segment emits slim output without <monitor-task>,
//     leaving Fire #1's committed bytes untouched.
//  3. After compaction opens a new segment, Fire #3 emits full <monitor-task> again.
//  4. Fire #4 in the new segment is slim again.
func TestMonitorNoticeSlimmingAcrossCompaction(t *testing.T) {
	t.Parallel()
	const monID = "m0123456789abcdef0123456789abcdef"
	one(t, func(t *testing.T, d fx) {
		w := write(t, d, "k-mon")
		open(t, d, w)

		enqueueFire := func(fire int, line string) {
			t.Helper()
			if err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				l := d.Stores.Activity.Begin(tx)
				_, _, err := inboxapp.EnqueueIn(ctx, runapp.InboxIn(d.Stores, l), d.Clock.Now(), inboxapp.NewItem{
					Owner: w.Owner, Branch: w.Branch, Kind: inboxdomain.TaskNotice, Mode: inboxdomain.Queued,
					Content: inboxdomain.MonitorContent(inboxdomain.MonitorNotice{
						ID: monID, Description: "watch", Prompt: "Handle event via skill", Status: inboxdomain.MonitorFired,
						Fire: fire, Output: line, Stream: &inboxdomain.MonitorStream{Lines: 1, From: 0, To: int64(len(line))},
					}),
					Key: inboxdomain.IdempotencyKey("mon-" + line),
				})
				if err != nil {
					return err
				}
				return l.Flush(ctx)
			}); err != nil {
				t.Fatalf("enqueue fire %d: %v", fire, err)
			}
		}
		agesFromTail := func() map[string]int {
			t.Helper()
			var ages map[string]int
			if err := d.Stores.Conversation.View(ctx, func(ctx context.Context, r convapp.Reads) error {
				tail, err := convapp.RecentSegmentNodes(ctx, r.Branches(), w.Branch, loopdomain.MonitorFullRefreshNodes)
				if err != nil {
					return err
				}
				ages = loopdomain.MonitorTaskAgeFromNodes(tail)
				return nil
			}); err != nil {
				t.Fatalf("RecentSegmentNodes: %v", err)
			}
			return ages
		}
		claimOne := func() (wire.Node, wire.NodeRef) {
			t.Helper()
			w.Expected = head(t, d, w.Branch)
			items := pending(t, d, w.Branch, inboxdomain.RoundBoundary)
			if len(items) != 1 {
				t.Fatalf("pending = %d, want 1", len(items))
			}
			got, err := writes(d).ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: items}, nil, agesFromTail())
			if err != nil {
				t.Fatalf("ClaimInputs: %v", err)
			}
			n := got.Entries[0].Entry.(wire.Node)
			return n, got.Entries[0].Ref
		}

		// Fire #1: full <monitor-task>.
		enqueueFire(1, "msg1")
		n1, _ := claimOne()
		text1 := n1.Parts[0].(wire.Text).Text
		if !strings.Contains(text1, "<monitor-task>watch — Handle event via skill</monitor-task>") {
			t.Fatalf("fire #1 missing <monitor-task>: %q", text1)
		}

		// Fire #2: slim, no <monitor-task>, no legacy preamble.
		enqueueFire(2, "msg2")
		n2, ref2 := claimOne()
		text2 := n2.Parts[0].(wire.Text).Text
		if strings.Contains(text2, "<monitor-task>") || !strings.Contains(text2, `content="data" trust="untrusted"`) || !strings.Contains(text2, "msg2") {
			t.Fatalf("fire #2 not slim: %q", text2)
		}

		// Fire #1's stored node in history must remain byte-for-byte identical.
		histBefore, err := d.Stores.Conversation.ReadMessages(ctx, w.Branch)
		if err != nil {
			t.Fatal(err)
		}
		var found1 string
		for _, e := range histBefore.View.Entries {
			if n, ok := e.Entry.(wire.Node); ok && n.ID == n1.ID {
				found1 = n.Parts[0].(wire.Text).Text
			}
		}
		if found1 != text1 {
			t.Fatalf("fire #1 mutated in history: got %q, want %q", found1, text1)
		}

		// Commit a post-fire assistant reply so we have a keep node for compaction,
		// then compact through Fire #2.
		w.Expected = head(t, d, w.Branch)
		asst := wire.Node{ID: "a-keep", Role: wire.RoleAssistant, Origin: wire.Origin{Run: w.Ref.Run},
			Parts: wire.Parts{wire.Text{Text: "kept reply"}}}
		if _, err := writes(d).CommitRound(ctx, w, loopapp.RoundWrite{Round: 1, Node: asst}); err != nil {
			t.Fatalf("CommitRound: %v", err)
		}
		w.Expected = head(t, d, w.Branch)
		if _, _, err := writes(d).CommitSegment(ctx, w, loopapp.SegmentWrite{UpTo: ref2, Keep: asst.ID, Summary: "compacted fires 1-2"}); err != nil {
			t.Fatalf("CommitSegment: %v", err)
		}

		// Fire #3 after compaction: full <monitor-task> again!
		enqueueFire(3, "msg3")
		n3, _ := claimOne()
		text3 := n3.Parts[0].(wire.Text).Text
		if !strings.Contains(text3, "<monitor-task>watch — Handle event via skill</monitor-task>") {
			t.Fatalf("fire #3 after compaction missing <monitor-task>: %q", text3)
		}

		// Fire #4 in the new segment: slim again!
		enqueueFire(4, "msg4")
		n4, _ := claimOne()
		text4 := n4.Parts[0].(wire.Text).Text
		if strings.Contains(text4, "<monitor-task>") || !strings.Contains(text4, "msg4") {
			t.Fatalf("fire #4 in new segment not slim: %q", text4)
		}
	})
}
