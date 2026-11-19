package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
)

func serve(f *fake, as kernel.OwnerID, method, target, body string) *httptest.ResponseRecorder {
	d := f.deps(logicalclock.New(t0))
	h := New(app.NewService(d.Bind, f), d)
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
