package activity

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func item(t kernel.TreeID, b kernel.BranchID) actdomain.ListItem {
	return actdomain.NewListItem(actdomain.Entry{Tree: t, Branch: b, Listed: true}, actdomain.ReadReceipt{})
}

// An agent entry is origin kind agent with its spawn and no group or
// primary; a run shows the client runId on its branch.
func TestBranchView(t *testing.T) {
	it := item(tree, branch)
	it.Origin = actdomain.OriginDelegation
	it.Spawn = &actdomain.Spawn{ParentTree: "t0", ParentBranch: "b0", RootTree: "t0", Depth: 1, ToolCall: "c1"}
	it.LatestRun = &actdomain.RunView{Run: "r1", ClientRun: "run-a", Status: actdomain.RunSucceeded}
	it.UnreadRuns = []actdomain.RunView{{Run: "r0", Status: actdomain.RunFailed}}
	raw, err := json.Marshal(names(nil).branchView(it))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"origin":      `{"kind":"agent","parent_tree_id":"t0","parent_session_id":"b0","root_tree_id":"t0","depth":1,"spawned_by_tool_call_id":"c1"}`,
		"latest_run":  `{"run_id":"run-a","session_id":"b1","status":"succeeded","final_message_id":0}`,
		"unread_runs": `[{"run_id":"r0","session_id":"b1","status":"failed","final_message_id":0}]`,
		"responders":  `[]`,
	} {
		if string(got[k]) != want {
			t.Errorf("%s = %s, want %s", k, got[k], want)
		}
	}
	for _, k := range []string{"group", "primary"} {
		if _, ok := got[k]; ok {
			t.Errorf("agent entry has %s", k)
		}
	}
}

// Every run shows the final message recorded when it ended, the latest
// one too: not the branch's path end, which may be a tool result.
func TestRunFinalIsRecorded(t *testing.T) {
	it := item(tree, branch)
	it.PathEnd = 9
	it.LatestRun = &actdomain.RunView{Run: "r1", Status: actdomain.RunFailed, FinalNo: 7}
	it.UnreadRuns = []actdomain.RunView{{Run: "r0", Status: actdomain.RunSucceeded, FinalNo: 3}, *it.LatestRun}
	it.ActiveRun = &actdomain.RunView{Run: "r2", Status: actdomain.RunRunning}
	v := names(nil).branchView(it)
	if v.LatestRun.FinalMessageID != 7 || v.UnreadRuns[0].FinalMessageID != 3 || v.UnreadRuns[1].FinalMessageID != 7 ||
		v.ActiveRun.FinalMessageID != 0 {
		t.Errorf("latest %+v unread %+v active %+v", v.LatestRun, v.UnreadRuns, v.ActiveRun)
	}
}

// apply turns the feed's frames into old events: the snapshot flagged,
// then only the trees a delta changed, each whole; a deleted tree, an
// emptied one, a tree already sent at its version and a preference frame.
func TestApply(t *testing.T) {
	snap := actdomain.Snapshot{Trees: []actdomain.TreeView{
		{Tree: "t1", Version: 1, Items: []actdomain.ListItem{item("t1", "b1"), item("t1", "b2")}},
		{Tree: "t2", Version: 2, Items: []actdomain.ListItem{item("t2", "b3")}},
		{Tree: "t3", Version: 1, Items: []actdomain.ListItem{}},
	}}
	u, send := apply(actapp.Frame{Snapshot: &snap}, nil)
	if !send || !u.Snapshot || len(u.Activities) != 2 {
		t.Fatalf("snapshot event %+v", u)
	}
	for _, tc := range []struct {
		name   string
		trees  []actdomain.TreeView
		want   map[kernel.TreeID]int
		delete bool
	}{
		{name: "t1 changed, whole", trees: []actdomain.TreeView{
			{Tree: "t1", Version: 3, Items: []actdomain.ListItem{item("t1", "b1"), item("t1", "b2")}}}, want: map[kernel.TreeID]int{"t1": 2}},
		{name: "t2 emptied", trees: []actdomain.TreeView{
			{Tree: "t2", Version: 4, Items: []actdomain.ListItem{}}}, want: map[kernel.TreeID]int{"t2": 0}},
		{name: "t1 deleted", trees: []actdomain.TreeView{
			{Tree: "t1", Version: 3, Deleted: true, Items: []actdomain.ListItem{}}}, want: map[kernel.TreeID]int{"t1": 0}, delete: true},
	} {
		u, send := apply(actapp.Frame{Trees: tc.trees}, nil)
		if !send || u.Snapshot || !slices.Equal(slices.Sorted(maps.Keys(u.Activities)), slices.Sorted(maps.Keys(tc.want))) {
			t.Fatalf("%s: event %+v", tc.name, u)
		}
		for id, n := range tc.want {
			if got := u.Activities[id]; len(got.Branches) != n || got.Deleted != tc.delete || got.Branches == nil {
				t.Errorf("%s: tree %s = %+v", tc.name, id, got)
			}
		}
	}
	if _, send := apply(actapp.Frame{PrefChanged: &actdomain.PrefChanged{Topic: "*"}}, nil); send {
		t.Fatal("a preference frame made an activity event")
	}
}

// A responder names its model by catalog name (an unknown one by id) and
// carries a saved agent's id only; a built-in agent has none.
func TestResponderNames(t *testing.T) {
	n := names{{ID: "mdl_1", Key: "k1", Name: "difftest-model"}}
	for _, tc := range []struct {
		in   actdomain.Responder
		want Responder
	}{
		{actdomain.Responder{Agent: "builtin:chat", Mode: "chat", Model: "mdl_1"}, Responder{Mode: "chat", Model: "difftest-model"}},
		{actdomain.Responder{Agent: "writer", Mode: "agent", Model: "mdl_9"}, Responder{Mode: "agent", Model: "mdl_9", AgentID: "writer"}},
		{actdomain.Responder{Mode: "chat", Model: "k1"}, Responder{Mode: "chat", Model: "difftest-model"}},
	} {
		if got := n.responder(tc.in); got != tc.want {
			t.Errorf("responder(%+v) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

// Every branch carries created_at, and a tree lists its branches oldest
// first, so two forks of one reply keep the order they were made in
// (s11).
func TestTreeViewCreatedOrder(t *testing.T) {
	early, late := item(tree, "b-late"), item(tree, "b-early")
	early.Branch, late.Branch = "zz", "aa"
	early.CreatedAt = time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	late.CreatedAt = early.CreatedAt.Add(time.Second)
	late.LastActivityAt, early.LastActivityAt = late.CreatedAt, early.CreatedAt
	v := names(nil).treeView(actdomain.TreeView{Tree: tree, Version: 1, Items: []actdomain.ListItem{late, early}})
	if len(v.Branches) != 2 || v.Branches[0].SessionID != "zz" || v.Branches[1].SessionID != "aa" {
		t.Fatalf("branches = %+v, want zz then aa", v.Branches)
	}
	raw, err := json.Marshal(v.Branches[0])
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if want := `"2026-11-02T08:00:00Z"`; string(got["created_at"]) != want {
		t.Fatalf("created_at = %s, want %s", got["created_at"], want)
	}
}
