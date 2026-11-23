package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/activity/httpapi"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func fixture() (*mem, http.Handler) {
	m := newMem()
	m.project(domain.BranchForked{Branch: "b1", Owner: "alice", Tree: "t1", Origin: domain.OriginUser, At: t0},
		domain.MessageCommitted{Branch: "b1", Head: 1, At: t0, Nodes: []wire.CommittedNode{{No: 1, Role: "user", Visible: true, Preview: "hi"}}},
		domain.TitleSet{Branch: "b1", Title: "Deploy"},
		domain.RunStarted{Branch: "b1", Run: "r1", ClientRun: "c1"},
		domain.RunEnded{Branch: "b1", Run: "r1", Outcome: domain.OutcomeCompleted})
	mux := http.NewServeMux()
	httpapi.Register(mux, httpapi.UseCases{GetList: app.NewGetList(m), Search: app.NewSearch(m),
		MarkRead: app.NewMarkRead(m, m.Bind), MarkUnread: app.NewMarkUnread(m, m.Bind), AckRuns: app.NewAckRuns(m, m.Bind)})
	return m, mux
}

func serve(h http.Handler, method, path, body string, p *kernel.Principal) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if p != nil {
		r = r.WithContext(identity.WithPrincipal(r.Context(), *p))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

var (
	alice = &kernel.Principal{Owner: "alice"}
	bob   = &kernel.Principal{Owner: "bob"}
)

// The read marks decode their bodies strictly and call no use case on a bad
// one; not found is 404 (code:conversation#23, on the new routes).
func TestMarks(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		p                        *kernel.Principal
		status                   int
		called                   bool
	}{
		{"read", "POST", "/activity/branches/b1/read", `{"up_to":1}`, alice, 204, true},
		{"read missing up_to", "POST", "/activity/branches/b1/read", `{}`, alice, 400, false},
		{"read null up_to", "POST", "/activity/branches/b1/read", `{"up_to":null}`, alice, 400, false},
		{"read string up_to", "POST", "/activity/branches/b1/read", `{"up_to":"1"}`, alice, 400, false},
		{"read negative", "POST", "/activity/branches/b1/read", `{"up_to":-1}`, alice, 400, false},
		{"read unknown field", "POST", "/activity/branches/b1/read", `{"up_to":1,"read":true}`, alice, 400, false},
		{"read trailing data", "POST", "/activity/branches/b1/read", `{"up_to":1}{}`, alice, 400, false},
		{"read other owner", "POST", "/activity/branches/b1/read", `{"up_to":1}`, bob, 404, true},
		{"read missing branch", "POST", "/activity/branches/nope/read", `{"up_to":1}`, alice, 404, true},
		{"read unauthenticated", "POST", "/activity/branches/b1/read", `{"up_to":1}`, nil, 401, false},
		{"unread", "POST", "/activity/branches/b1/unread", ``, alice, 204, true},
		{"ack", "POST", "/activity/trees/t1/ack", `{"runs":["c1"]}`, alice, 204, true},
		{"ack empty", "POST", "/activity/trees/t1/ack", `{"runs":[]}`, alice, 400, false},
		{"ack not a list", "POST", "/activity/trees/t1/ack", `{"runs":"c1"}`, alice, 400, false},
		{"ack other tree", "POST", "/activity/trees/t9/ack", `{"runs":["c1"]}`, alice, 404, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, h := fixture()
			w := serve(h, c.method, c.path, c.body, c.p)
			if w.Code != c.status || (m.txs > 0) != c.called {
				t.Fatalf("status %d (%s), use case called %v; want %d, %v", w.Code, w.Body, m.txs > 0, c.status, c.called)
			}
		})
	}
}

// The list is every tree whole at its version; after an ack of the client
// run id the entry is read and its tree one version on.
func TestListAfterMarks(t *testing.T) {
	_, h := fixture()
	list := func() app.TreesJSON {
		t.Helper()
		w := serve(h, "GET", "/activity/list", "", alice)
		var out app.TreesJSON
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("list %d %s", w.Code, w.Body)
		}
		return out
	}
	snap := list()
	b := snap.Trees["t1"].Branches[0]
	if !b.HasUnread || b.LatestRun.RunID != "c1" || b.ReadUpTo != 1 || b.Title != "Deploy" {
		t.Fatalf("snapshot %+v", snap)
	}
	if w := serve(h, "POST", "/activity/trees/t1/ack", `{"runs":["c1"]}`, alice); w.Code != 204 {
		t.Fatalf("ack %d", w.Code)
	}
	after := list()
	if got := after.Trees["t1"]; got.Branches[0].HasUnread || got.Version != snap.Trees["t1"].Version+1 {
		t.Fatalf("after ack %+v", after)
	}
	w := serve(h, "GET", "/activity/search?q=dep", "", alice)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"branch_id":"b1"`) {
		t.Fatalf("search %d %s", w.Code, w.Body)
	}
	if w := serve(h, "GET", "/activity/search?q=", "", alice); w.Code != 400 {
		t.Fatalf("empty search %d", w.Code)
	}
}
