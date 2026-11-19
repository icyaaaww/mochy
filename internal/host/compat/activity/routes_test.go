package activity

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
)

// TestSetActivityRead ports old internal/api/activity_read_test.go
// (code:conversation#23, conversation row 11): the body must be
// {"read":bool}; a missing, null or string read is 400 and calls nothing;
// another owner's branch is 403 and marks nothing; a deleted one 404; 200
// answers the branch's tree under "activities".
func TestSetActivityRead(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
		calls      []string
		owner      kernel.OwnerID
		treeErr    error
	}{
		{name: "read", body: `{"read":true}`, code: 200, calls: []string{"tree b1", "read b1"}},
		{name: "unread", body: `{"read":false}`, code: 200, calls: []string{"tree b1", "unread b1"}},
		{name: "missing", body: `{}`, code: 400},
		{name: "null", body: `{"read":null}`, code: 400},
		{name: "wrong type", body: `{"read":"true"}`, code: 400},
		{name: "forbidden", body: `{"read":true}`, code: 403, owner: "u2", calls: []string{"tree b1"}},
		{name: "deleted", body: `{"read":false}`, code: 404, treeErr: kit.ErrNoBranch, calls: []string{"tree b1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			f.treeErr = tc.treeErr
			if tc.owner != "" {
				f.owner = tc.owner
			}
			w := serve(t, f.deps(), http.MethodPut, "/v1/sessions/b1/read", tc.body)
			if w.Code != tc.code || !slices.Equal(f.calls, tc.calls) {
				t.Fatalf("status=%d body=%s calls=%v, want %d %v", w.Code, w.Body.String(), f.calls, tc.code, tc.calls)
			}
			if tc.code != 200 {
				return
			}
			var out struct {
				Activities map[kernel.TreeID]TreeActivity `json:"activities"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Activities[tree].Branches) != 1 {
				t.Fatalf("answer %s: %v", w.Body.String(), err)
			}
		})
	}
}

// The automatic receipt: a tree id or a branch id names the tree; the
// run ids reach AckRuns as given; a bad body is 400 and calls nothing; an
// unknown tree is 404; success is 204.
func TestAckRuns(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		code             int
		tree             kernel.TreeID
		markErr          error
	}{
		{name: "tree id", path: "/v1/sessions/t1/read", body: `{"run_ids":["r1","r2"]}`, code: 204, tree: tree},
		{name: "branch id", path: "/v1/sessions/b1/read", body: `{"run_ids":["r1","r2"]}`, code: 204, tree: tree},
		{name: "bad body", path: "/v1/sessions/t1/read", body: `{"run_ids":"r1"}`, code: 400},
		{name: "too many", path: "/v1/sessions/t1/read", body: `{"run_ids":[` + strings.Repeat(`"r",`, maxRuns) + `"r"]}`, code: 400},
		{name: "unknown tree", path: "/v1/sessions/t9/read", body: `{"run_ids":["r1"]}`, code: 404, tree: "t9",
			markErr: actdomain.ErrEntryNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			f.markErr = tc.markErr
			w := serve(t, f.deps(), http.MethodPost, tc.path, tc.body)
			if w.Code != tc.code || f.ackTree != tc.tree {
				t.Fatalf("status=%d body=%s acked tree %q, want %d %q", w.Code, w.Body.String(), f.ackTree, tc.code, tc.tree)
			}
			if tc.code == 204 && !slices.Equal(f.acked, []kernel.RunID{"r1", "r2"}) {
				t.Fatalf("acked %v", f.acked)
			}
		})
	}
}

// GET /sessions/activity is {activities:{tree:TreeActivity}} in the old
// field names; a tree with no listed entry is left out.
func TestSnapshot(t *testing.T) {
	f := newFake()
	f.list.Trees = append(f.list.Trees, actdomain.TreeView{Tree: "t2", Version: 2, Items: []actdomain.ListItem{}})
	w := serve(t, f.deps(), http.MethodGet, "/v1/sessions/activity", "")
	var out struct {
		Activities map[string]map[string]json.RawMessage `json:"activities"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || len(out.Activities) != 1 {
		t.Fatalf("status=%d body=%s: %v", w.Code, w.Body.String(), err)
	}
	var branches []map[string]json.RawMessage
	if err := json.Unmarshal(out.Activities["t1"]["branches"], &branches); err != nil || len(branches) != 1 {
		t.Fatalf("branches %s: %v", out.Activities["t1"]["branches"], err)
	}
	b := branches[0]
	for _, k := range []string{"session_id", "tree_id", "title", "last_message", "pinned", "updated_at", "responders",
		"running", "has_unread", "unread_runs"} {
		if _, ok := b[k]; !ok {
			t.Errorf("entry has no %q: %v", k, b)
		}
	}
	for _, k := range []string{"origin", "primary", "marked_unread", "active_run", "latest_run", "path_end"} {
		if _, ok := b[k]; ok {
			t.Errorf("entry has %q: %v", k, b)
		}
	}
	if string(out.Activities["t1"]["version"]) != "3" || string(b["session_id"]) != `"b1"` {
		t.Fatalf("tree %v", out.Activities["t1"])
	}
}

// Without a feed the stream is 503, as the old one without pubsub.
func TestEventsUnavailable(t *testing.T) {
	if w := serve(t, newFake().deps(), http.MethodGet, "/v1/sessions/activity/events", ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", w.Code)
	}
}
