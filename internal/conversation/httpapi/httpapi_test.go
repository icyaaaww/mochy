package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func serve(f *fake, as kernel.OwnerID, method, target, body string) *httptest.ResponseRecorder {
	d := f.deps(logicalclock.New(t0))
	h := http.NewServeMux()
	Register(h, app.NewService(d.Bind, f), d, Config{})
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if as != "" {
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: as}))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStatus(t *testing.T) {
	for _, c := range []struct {
		name         string
		as           kernel.OwnerID
		method, path string
		body         string
		want         int
	}{
		{"map without principal", "", "GET", "/trees/t/map", "", http.StatusUnauthorized},
		{"patch without principal", "", "PATCH", "/branches/r", `{"pinned":true}`, http.StatusUnauthorized},
		{"map", "o", "GET", "/trees/t/map", "", http.StatusOK},
		{"map of another owner", "x", "GET", "/trees/t/map", "", http.StatusNotFound},
		{"map of a missing tree", "o", "GET", "/trees/none/map", "", http.StatusNotFound},
		{"map of a malformed id", "o", "GET", "/trees/a:b/map", "", http.StatusBadRequest},
		{"history", "o", "GET", "/branches/c/history?limit=10", "", http.StatusOK},
		{"history of another owner", "x", "GET", "/branches/c/history", "", http.StatusNotFound},
		{"history of a missing branch", "o", "GET", "/branches/none/history", "", http.StatusNotFound},
		{"history before off the path", "o", "GET", "/branches/c/history?before=z:3", "", http.StatusBadRequest},
		{"history malformed before", "o", "GET", "/branches/c/history?before=c", "", http.StatusBadRequest},
		{"history limit too large", "o", "GET", "/branches/c/history?limit=501", "", http.StatusBadRequest},
		{"patch nothing", "o", "PATCH", "/branches/r", `{}`, http.StatusBadRequest},
		{"patch unknown field", "o", "PATCH", "/branches/r", `{"color":"red"}`, http.StatusBadRequest},
		{"patch empty title", "o", "PATCH", "/branches/r", `{"title":"  "}`, http.StatusBadRequest},
		{"patch unchanged", "o", "PATCH", "/branches/r", `{"title":"hello","pinned":false}`, http.StatusNoContent},
		{"patch missing branch", "o", "PATCH", "/branches/none", `{"pinned":true}`, http.StatusNotFound},
		{"patch of another owner", "x", "PATCH", "/branches/r", `{"pinned":true}`, http.StatusNotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			rec := serve(f, c.as, c.method, c.path, c.body)
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d; body %s", rec.Code, c.want, rec.Body)
			}
			if c.want == http.StatusNoContent && f.saves != 0 {
				t.Errorf("%d meta saves for a no-op", f.saves)
			}
		})
	}
}

func TestTreeMapBody(t *testing.T) {
	rec := serve(newFake(), "o", "GET", "/trees/t/map", "")
	var got treeMapJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Tree != "t" || got.Root != "r" || len(got.Branches) != 2 {
		t.Fatalf("map = %+v", got)
	}
	c, r := got.Branches[0], got.Branches[1]
	if c.ID != "c" || c.Parent != "r" || c.ForkAt == nil || *c.ForkAt != (refJSON{"r", 1}) || r.ForkAt != nil {
		t.Errorf("branches = %+v", got.Branches)
	}
	// Neither branch has a node of its own, so c does not grow from r's
	// tail and both are leaves.
	if len(got.Leaves) != 2 || got.Leaves[0] != "c" || got.Leaves[1] != "r" {
		t.Errorf("leaves = %v, want [c r]", got.Leaves)
	}
}

func TestHistoryBodyAtGenesis(t *testing.T) {
	rec := serve(newFake(), "o", "GET", "/branches/c/history", "")
	if body := strings.TrimSpace(rec.Body.String()); body != `{"entries":[]}` {
		t.Fatalf("body = %s", body)
	}
}

func TestHistoryIncludesInstructionsHash(t *testing.T) {
	f := newFake()
	encode := func(e wire.Entry) wire.RawEntry {
		t.Helper()
		raw, err := wire.Encode(e)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	f.logs = map[kernel.BranchID][]wire.RawEntry{
		"r": {
			encode(wire.Root{}),
			encode(wire.Node{ID: "u1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "hi"}}}),
			encode(wire.Node{
				ID:   "e1",
				Role: wire.RoleInjection,
				ContextEpoch: &wire.ContextEpoch{
					Instructions:     "be helpful",
					InstructionsHash: "hash-epoch-1",
					Reason:           wire.EpochReasonInitial,
				},
			}),
			encode(wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "hello"}}}),
			encode(wire.Node{ID: "u2", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "more"}}}),
		},
	}
	rv := f.views["r"]
	rv.Head = 5
	rv.Path = domain.Path{{Branch: "r", UpTo: 5}}
	f.views["r"] = rv

	// Even with limit=1 (so page 1 only contains u2), history walks backwards to find e1's instructions_hash.
	rec := serve(f, "o", "GET", "/branches/r/history?limit=1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got historyJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.InstructionsHash != "hash-epoch-1" {
		t.Fatalf("instructions_hash = %q, want %q", got.InstructionsHash, "hash-epoch-1")
	}
	if len(got.Entries) != 1 || got.Next != "r:5" {
		t.Fatalf("page = (%d entries, next=%q), want (1 entry, next=r:5)", len(got.Entries), got.Next)
	}

	// An orphan delta without any preceding ContextEpoch yields empty instructions_hash.
	orphan := "orphan"
	f.logs["c"] = []wire.RawEntry{
		encode(wire.Root{}),
		encode(wire.Node{
			ID:           "d_orphan",
			Role:         wire.RoleInjection,
			ContextDelta: &wire.ContextDelta{SetInstructions: &orphan, InstructionsHash: wire.InstructionsHash(orphan)},
		}),
	}
	cv := f.views["c"]
	cv.Head = 2
	cv.Path = domain.Path{{Branch: "c", UpTo: 2}}
	f.views["c"] = cv
	recOrphan := serve(f, "o", "GET", "/branches/c/history", "")
	if recOrphan.Code != http.StatusOK {
		t.Fatalf("orphan status = %d", recOrphan.Code)
	}
	var gotOrphan historyJSON
	if err := json.Unmarshal(recOrphan.Body.Bytes(), &gotOrphan); err != nil {
		t.Fatal(err)
	}
	if gotOrphan.InstructionsHash != "" {
		t.Fatalf("orphan delta InstructionsHash = %q, want empty", gotOrphan.InstructionsHash)
	}
}
