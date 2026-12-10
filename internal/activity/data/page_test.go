package data_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func (h *harness) seedTree(owner kernel.OwnerID, tree kernel.TreeID, branch kernel.BranchID, at time.Time, title, preview string, pinned bool) {
	h.t.Helper()
	h.no++
	h.seq[branch]++
	facts := []domain.Fact{
		domain.BranchForked{Branch: branch, Owner: owner, Tree: tree, Origin: domain.OriginUser, At: at},
		domain.MessageCommitted{Branch: branch, Head: h.seq[branch], At: at,
			Nodes: []wire.CommittedNode{{No: h.no, Role: "user", Visible: true, Preview: preview}}},
	}
	if title != "" {
		facts = append(facts, domain.TitleSet{Branch: branch, Title: title})
	}
	if pinned {
		facts = append(facts, domain.PinSet{Branch: branch, Pinned: true})
	}
	h.project(facts...)
}

// TestPageKeysetPagination verifies tree-level keyset pagination on both
// engines: pinned-first ordering, multi-branch aggregation (any pinned + max
// last_activity_at), sub-second and exact timestamp ties broken by tree DESC,
// full coverage with no gaps or duplicates across page sizes, exact boundary
// next_cursor omission, owner isolation and unlisted tree exclusion.
func TestPageKeysetPagination(t *testing.T) {
	engines(t, func(t *testing.T, h *harness) {
		ctx := t.Context()
		// Pinned trees (sorted ahead of unpinned even when older):
		// - tp_multi: branch 1 pinned at t0+1s (2 messages so it stays a leaf after fork),
		//   branch 2 unpinned forked from seq 1 at t0+10s -> key (true, t0+10s, tp_multi)
		// - tp_old: pinned at t0+2s -> key (true, t0+2s, tp_old)
		h.seedTree("alice", "tp_multi", "bp_m1", t0.Add(1*time.Second), "Pin Multi 1", "p1", true)
		u1No := h.no
		h.no++
		h.seq["bp_m1"]++
		h.project(domain.MessageCommitted{Branch: "bp_m1", Head: h.seq["bp_m1"], At: t0.Add(1 * time.Second),
			Nodes: []wire.CommittedNode{{No: h.no, Role: "assistant", Visible: true, Preview: "p1-reply"}}})
		h.no++
		h.seq["bp_m2"]++
		h.project(
			domain.BranchForked{Branch: "bp_m2", Owner: "alice", Tree: "tp_multi", Parent: "bp_m1", ForkAt: wire.NodeRef{Branch: "bp_m1", Seq: 1}, AtNo: u1No, Origin: domain.OriginUser, At: t0.Add(10 * time.Second)},
			domain.MessageCommitted{Branch: "bp_m2", Head: h.seq["bp_m2"], At: t0.Add(10 * time.Second),
				Nodes: []wire.CommittedNode{{No: h.no, Role: "user", Visible: true, Preview: "p2"}}},
		)
		h.seedTree("alice", "tp_old", "bp_old", t0.Add(2*time.Second), "Pin Old", "po", true)

		// Unpinned trees with sub-second precision and exact timestamp ties:
		// - tu_ns2: t0+50s+500ns
		// - tu_ns1: t0+50s+100ns
		// - tu_tie_z, tu_tie_m, tu_tie_a: all at t0+40s -> tie broken by tree DESC (z, m, a)
		h.seedTree("alice", "tu_ns1", "bu_ns1", t0.Add(50*time.Second+100*time.Nanosecond), "NS1", "m", false)
		h.seedTree("alice", "tu_ns2", "bu_ns2", t0.Add(50*time.Second+500*time.Nanosecond), "NS2", "m", false)
		tieAt := t0.Add(40 * time.Second)
		h.seedTree("alice", "tu_tie_a", "bu_ta", tieAt, "Tie A", "m", false)
		h.seedTree("alice", "tu_tie_z", "bu_tz", tieAt, "Tie Z", "m", false)
		h.seedTree("alice", "tu_tie_m", "bu_tm", tieAt, "Tie M", "m", false)

		// Another owner's tree and an unlisted-only tree must never appear.
		h.seedTree("bob", "tb_other", "bb_other", t0.Add(99*time.Second), "Bob", "m", true)
		h.project(domain.BranchForked{Branch: "bu_empty", Owner: "alice", Tree: "tu_empty", Origin: domain.OriginUser, At: t0.Add(80 * time.Second)})

		wantOrder := []kernel.TreeID{
			"tp_multi",
			"tp_old",
			"tu_ns2",
			"tu_ns1",
			"tu_tie_z",
			"tu_tie_m",
			"tu_tie_a",
		}

		for _, pageSize := range []int{1, 2, 3, 7, 50} {
			var got []kernel.TreeID
			var cursor *domain.TreeCursor
			pages := 0
			for {
				pages++
				if pages > len(wantOrder)+2 {
					t.Fatalf("limit=%d: pagination did not terminate", pageSize)
				}
				page, err := h.s.Page(ctx, "alice", cursor, pageSize)
				if err != nil {
					t.Fatalf("limit=%d page %d: %v", pageSize, pages, err)
				}
				if len(page.Trees) > pageSize {
					t.Fatalf("limit=%d page %d: got %d trees", pageSize, pages, len(page.Trees))
				}
				for _, tr := range page.Trees {
					got = append(got, tr.Tree)
					if tr.Tree == "tp_multi" && len(tr.Items) != 2 {
						t.Fatalf("tp_multi returned %d branches, want 2", len(tr.Items))
					}
				}
				if page.NextCursor == nil {
					break
				}
				// Verify cursor survives wire round-trip.
				enc := app.EncodeCursor(page.NextCursor)
				parsed, err := app.ParseCursor(enc)
				if err != nil {
					t.Fatalf("ParseCursor(%q): %v", enc, err)
				}
				cursor = &parsed
			}
			if !slices.Equal(got, wantOrder) {
				t.Fatalf("limit=%d order = %v, want %v", pageSize, got, wantOrder)
			}
			// Exact boundary (pageSize == 7) must terminate on page 1 with nil NextCursor.
			if pageSize == len(wantOrder) && pages != 1 {
				t.Fatalf("limit=%d took %d pages, want 1", pageSize, pages)
			}
		}
	})
}

// TestSearchListOrderAndLineTitle verifies Search sorts by list order
// (pinned DESC, last_activity_at DESC, branch ASC, matching domain.Order)
// before LIMIT and matches line_title stored inside body JSON alongside title
// and preview.
func TestSearchListOrderAndLineTitle(t *testing.T) {
	engines(t, func(t *testing.T, h *harness) {
		ctx := t.Context()
		// Older branch with alphabetically smallest ID: must NOT win when limit=2.
		h.seedTree("alice", "t1", "b_aaa", t0.Add(1*time.Second), "Signal alpha", "body", false)
		// Newer unpinned branches with exact timestamp tie: branch ASC picks b_mmm before b_zzz.
		tieAt := t0.Add(20 * time.Second)
		h.seedTree("alice", "t2", "b_mmm", tieAt, "Signal mid", "body", false)
		h.seedTree("alice", "t3", "b_zzz", tieAt, "Signal top", "body", false)
		// Pinned branch (oldest timestamp, still first in list order).
		h.seedTree("alice", "t4", "b_pin", t0.Add(5*time.Second), "Signal pinned", "body", true)

		search := app.NewSearch(h.s)
		top2, err := search.Do(ctx, alice, "signal", 2)
		if err != nil {
			t.Fatalf("search limit 2: %v", err)
		}
		if len(top2) != 2 || top2[0].Branch != "b_pin" || top2[1].Branch != "b_mmm" {
			t.Fatalf("top2 = [%v], want [b_pin, b_mmm]", branchIDs(top2))
		}
		all, err := search.Do(ctx, alice, "signal", 10)
		if err != nil {
			t.Fatalf("search all: %v", err)
		}
		want := []kernel.BranchID{"b_pin", "b_mmm", "b_zzz", "b_aaa"}
		if got := branchIDs(all); !slices.Equal(got, want) {
			t.Fatalf("all = %v, want %v", got, want)
		}

		// Create a second line in a tree so Regroup sets line_title in body JSON.
		h.no++
		u1No := h.no
		h.seq["line_main"]++
		h.project(
			domain.BranchForked{Branch: "line_main", Owner: "alice", Tree: "t_lines", Origin: domain.OriginUser, At: t0.Add(30 * time.Second)},
			domain.MessageCommitted{Branch: "line_main", Head: h.seq["line_main"], At: t0.Add(30 * time.Second),
				Nodes: []wire.CommittedNode{{No: u1No, Role: "user", Visible: true, Turn: true, Preview: "first line prompt"}}},
			domain.TitleSet{Branch: "line_main", Title: "Root Title"},
		)
		h.no++
		a1No := h.no
		h.seq["line_main"]++
		h.project(domain.MessageCommitted{Branch: "line_main", Head: h.seq["line_main"], At: t0.Add(31 * time.Second),
			Nodes: []wire.CommittedNode{{No: a1No, Role: "assistant", Visible: true, Preview: "reply one"}}})
		// Grow line_main by domain.LineTurns (3) user turns past a1 first so
		// line_main keeps the root line ("0"); then line_alt forked from a1 with
		// 3 user turns becomes a second titled line with LineTitle="UniqueLine".
		for i, text := range []string{"main turn 2", "main turn 3", "main turn 4"} {
			h.no++
			h.seq["line_main"]++
			h.project(domain.MessageCommitted{Branch: "line_main", Head: h.seq["line_main"], At: t0.Add(time.Duration(32+i) * time.Second),
				Nodes: []wire.CommittedNode{{No: h.no, Role: "user", Visible: true, Turn: true, Preview: text}}})
		}

		// Fork from a1 and add domain.LineTurns (3) user turns so Regroup promotes
		// line_alt into its own line with LineTitle taken from its first user turn,
		// while its latest preview is replaced by an ordinary assistant reply.
		h.project(domain.BranchForked{Branch: "line_alt", Owner: "alice", Tree: "t_lines", Parent: "line_main",
			ForkAt: wire.NodeRef{Branch: "line_main", Seq: 2}, AtNo: a1No, Origin: domain.OriginUser, At: t0.Add(36 * time.Second)})
		for i, text := range []string{"UniqueLine", "second alt turn", "third alt turn"} {
			h.no++
			h.seq["line_alt"]++
			h.project(domain.MessageCommitted{Branch: "line_alt", Head: h.seq["line_alt"], At: t0.Add(time.Duration(36+i) * time.Second),
				Nodes: []wire.CommittedNode{{No: h.no, Role: "user", Visible: true, Turn: true, Preview: text}}})
		}
		h.no++
		h.seq["line_alt"]++
		h.project(domain.MessageCommitted{Branch: "line_alt", Head: h.seq["line_alt"], At: t0.Add(40 * time.Second),
			Nodes: []wire.CommittedNode{{No: h.no, Role: "assistant", Visible: true, Preview: "ordinary reply"}}})

		if it := h.items()["line_alt"]; it.LineTitle != "UniqueLine" || it.Title == "UniqueLine" || it.Preview.Text == "UniqueLine" {
			t.Fatalf("fixture setup did not isolate line_title: title=%q line_title=%q preview=%q", it.Title, it.LineTitle, it.Preview.Text)
		}
		found, err := search.Do(ctx, alice, "uniqueline", 10)
		if err != nil || len(found) != 1 || found[0].Branch != "line_alt" {
			t.Fatalf("search line_title = %v (%v), want [line_alt]", branchIDs(found), err)
		}
	})
}

func branchIDs(items []domain.ListItem) []kernel.BranchID {
	out := make([]kernel.BranchID, len(items))
	for i, it := range items {
		out[i] = it.Branch
	}
	return out
}
