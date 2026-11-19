package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// A fork cycle is a shape the old code could not have written; it fails
// its tree alone and is reported, as a bad message does.
func TestImportForkCycleFailsOnlyItsTree(t *testing.T) {
	v := newV0()
	v.users = []string{alice, bob}
	v.trees[alice] = []Tree{{ID: "tree_bad", CreatedAt: at(0), SessionPins: true, Sessions: []Session{
		{ID: "session_root"}, {ID: "session_b"}, {ID: "session_c"}}}}
	v.messages["tree_bad"] = []Message{
		msgRow(1, "session_root", 0, "user", text("user", "root")),
		msgRow(10, "session_b", 20, "user", text("user", "b")),
		msgRow(20, "session_c", 10, "assistant", text("assistant", "c")),
	}
	oneTree(v, alice, "tree_ok", "session_ok", 100)
	oneTree(v, bob, "tree_bob", "session_bob", 200)
	s := newSink()
	rep, err := importer(v, nil, s, oidcID, oldKey).Do(t.Context())
	if err != nil {
		t.Fatalf("the import failed on a fork cycle: %v", err)
	}
	if rep.FailedTrees != 1 || len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Item, "tree_bad") {
		t.Fatalf("report %+v, want tree_bad failed alone", rep)
	}
	ids := map[kernel.TreeID]bool{}
	for _, tree := range s.trees {
		ids[tree.ID] = true
	}
	if !ids["tree_ok"] || !ids["tree_bob"] || ids["tree_bad"] {
		t.Fatalf("restored trees %v", ids)
	}
}

// Bad rows in the old database fail the item they are in and nothing more:
// a message that is not JSON or has a field of the wrong type, a first
// message whose parent is in another tree, fail that tree alone and are
// reported; an image whose bytes are cut off is a note in its message and
// the tree still imports. The trees around it, the user's usage and memory,
// and the users after it are imported, and the import neither fails nor
// panics.
func TestImportBadRowsFailOnlyTheirTree(t *testing.T) {
	cutImage := data(map[string]any{"role": "user", "content": "look", "user_input_multi_content": []any{
		map[string]any{"type": "image_url", "image": map[string]any{"base64data": "cG5nL", "mime_type": "image/png"}}}})
	for _, tc := range []struct {
		name  string
		rows  []Message
		stays bool // the tree imports
	}{
		{"message_data is not JSON", []Message{{ID: 10, Session: "session_bad", Role: "user", Data: json.RawMessage(`{"role":`)}}, false},
		{"a field of the wrong type", []Message{{ID: 10, Session: "session_bad", Role: "user", Data: json.RawMessage(`{"role": 5}`)}}, false},
		{"the parent is in another tree", []Message{msgRow(10, "session_bad", 100, "user", text("user", "x"))}, false},
		{"an image cut off", []Message{{ID: 10, Session: "session_bad", Role: "user", Data: cutImage}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newV0()
			v.users = []string{alice, bob}
			oneTree(v, alice, "tree_bad", "session_bad", 10)
			v.messages["tree_bad"] = tc.rows
			oneTree(v, alice, "tree_ok", "session_ok", 100)
			oneTree(v, bob, "tree_bob", "session_bob", 200)
			v.usage[alice] = []UsageEvent{{ID: 1, Model: "m", Success: true}}
			s := newSink()
			rep, err := importer(v, nil, s, oidcID, oldKey).Do(t.Context())
			if err != nil {
				t.Fatalf("the import failed on a bad row: %v", err)
			}
			wantTrees, wantFailed, wantProblems, wantMissing := 2, 0, 0, 1
			if !tc.stays {
				wantTrees, wantFailed, wantProblems, wantMissing = 1, 1, 1, 0
			}
			if rep.Trees != wantTrees+1 || rep.FailedTrees != wantFailed || len(rep.Problems) != wantProblems || rep.MissingImages != wantMissing ||
				len(rep.Accounts) != 2 {
				t.Errorf("report %+v, want %d trees and %d failed over two users, %d problems, %d missing images", rep, wantTrees+1, wantFailed, wantProblems, wantMissing)
			}
			ids := map[kernel.TreeID]bool{}
			for _, tree := range s.trees {
				ids[tree.ID] = true
			}
			if !ids["tree_ok"] || !ids["tree_bob"] || ids["tree_bad"] != tc.stays {
				t.Errorf("restored trees %v", ids)
			}
			if len(s.records) != 1 || len(s.memory) != 2 || len(s.memory[0].Threads) != wantTrees {
				t.Errorf("usage records %d, memory states %d with %d threads of the first user, want 1, 2 and %d", len(s.records), len(s.memory), len(s.memory[0].Threads), wantTrees)
			}
			if !tc.stays && !strings.Contains(rep.Problems[0].Item, "tree_bad") {
				t.Errorf("problem %+v does not name the tree", rep.Problems[0])
			}
		})
	}
}
