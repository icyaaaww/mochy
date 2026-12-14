package httpapi_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/activity/httpapi"
	"github.com/mochyai/mochy/internal/msg/wire"
)

var updateWebList = flag.Bool("update-web-list", false, "rewrite the web client's activity list responses")

// webListFile is what the list and search routes answer. The web client's
// tests read it and map these bodies, so a renamed or dropped field fails
// there; it lives here so that a change to it from either side runs this
// test too.
var webListFile = filepath.Join("testdata", "web-list.json")

// The responses cover every field the list writes: a page with a delegated
// tree (its spawn, a run still going) and a pinned tree marked unread, and
// its next cursor; a tree with a fork, a responder, an unread run and a
// failed run with its stop; and a search hit.
func TestListResponsesForTheWebClient(t *testing.T) {
	m := newMem()
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	m.project(
		domain.BranchForked{Branch: "b1", Owner: "alice", Tree: "t1", Origin: domain.OriginUser, At: at(1)},
		domain.MessageCommitted{Branch: "b1", Head: 2, At: at(2), Nodes: []wire.CommittedNode{
			{No: 1, Role: "user", Visible: true, Preview: "deploy it"},
			{No: 2, Role: "assistant", Run: "r1", Visible: true, Preview: "Deployed.",
				Responder: &wire.Responder{Agent: "agent_1", Mode: "agent", Model: "model-a", Upstream: "model-a-2026"}},
		}},
		domain.TitleSet{Branch: "b1", Title: "Deploy"},
		domain.RunStarted{Branch: "b1", Run: "r1", ClientRun: "c1", At: at(1)},
		domain.RunEnded{Branch: "b1", Run: "r1", Outcome: domain.OutcomeCompleted, FinalNo: 2},
		domain.BranchForked{Branch: "b2", Owner: "alice", Tree: "t1", Parent: "b1", AtNo: 1, Origin: domain.OriginUser, At: at(3)},
		domain.MessageCommitted{Branch: "b2", Head: 1, At: at(3), Nodes: []wire.CommittedNode{
			{No: 2, Role: "user", Visible: true, Preview: "deploy to staging"},
		}},
		domain.RunStarted{Branch: "b2", Run: "r2", ClientRun: "c2", At: at(3)},
		domain.RunEnded{Branch: "b2", Run: "r2", Outcome: domain.OutcomeFailed, FinalNo: 1,
			Stop: &wire.RunStop{Kind: "all_channels_failed", Channel: "ch", ProviderID: "p1", Error: "429", At: at(4)}},
		domain.BranchForked{Branch: "b3", Owner: "alice", Tree: "t2", Origin: domain.OriginDelegation, At: at(5),
			Spawn: &domain.Spawn{ParentTree: "t1", ParentBranch: "b1", RootTree: "t1", Depth: 1, ToolCall: "call_1",
				AgentID: "agent_2", AgentName: "Planner", Task: "Plan the rollout"}},
		domain.RunStarted{Branch: "b3", Run: "r3", ClientRun: "c3", At: at(5)},
		domain.BranchForked{Branch: "b4", Owner: "alice", Tree: "t3", Origin: domain.OriginUser, At: at(0)},
		domain.MessageCommitted{Branch: "b4", Head: 1, At: at(0), Nodes: []wire.CommittedNode{{No: 1, Role: "user", Visible: true, Preview: "notes"}}},
		domain.PinSet{Branch: "b4", Pinned: true},
	)
	mux := http.NewServeMux()
	httpapi.Register(mux, httpapi.UseCases{GetList: app.NewGetList(m), Search: app.NewSearch(m),
		MarkRead: app.NewMarkRead(m, m.Bind), MarkUnread: app.NewMarkUnread(m, m.Bind), AckRuns: app.NewAckRuns(m, m.Bind)})

	if w := serve(mux, "POST", "/activity/branches/b4/unread", "", alice); w.Code != 204 {
		t.Fatalf("mark unread = %d %s", w.Code, w.Body)
	}

	responses := map[string]json.RawMessage{}
	for name, path := range map[string]string{
		"page":   "/activity/list?limit=2",
		"tree":   "/activity/list?tree=t1",
		"search": "/activity/search?q=deploy",
	} {
		w := serve(mux, "GET", path, "", alice)
		if w.Code != 200 {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body)
		}
		responses[name] = json.RawMessage(w.Body.Bytes())
	}
	got, err := json.MarshalIndent(responses, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updateWebList {
		if err := os.WriteFile(webListFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(webListFile)
	if err != nil {
		t.Fatalf("%v; rerun with -update-web-list", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date; rerun with -update-web-list and run the web tests\ngot:\n%s", webListFile, got)
	}
}
