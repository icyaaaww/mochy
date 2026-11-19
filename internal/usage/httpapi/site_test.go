package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/usage/app"
	"github.com/mochyai/mochy/internal/usage/httpapi"
)

// TestNotFound: a run or tree the caller has no usage of is 404, the
// answer for another owner's as well as for none at all, whatever the
// caller's admin flag.
func TestNotFound(t *testing.T) {
	h := handler(fixture())
	for _, target := range []string{"/api/usage/runs/r-none", "/api/usage/runs/r-none?scope=lineage",
		"/api/usage/runs/r-none?scope=subtree", "/api/usage/trees/t-none"} {
		if code, body := serve(t, h, "o-a", target); code != http.StatusNotFound || body["error"] != "not_found" {
			t.Errorf("%s = %d %v; want 404 not_found", target, code, body)
		}
	}
	v := fixture()
	v.data["o-admin"] = ownerData{}
	req := httptest.NewRequest(http.MethodGet, "/api/usage/runs/r1", nil)
	req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: "o-admin", Admin: true}))
	rec := httptest.NewRecorder()
	handler(v).ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("admin reading o-a's run = %d %s; want 404", rec.Code, rec.Body)
	}
}

// TestSite: GET /api/usage/site is the site-wide summary, admin only.
func TestSite(t *testing.T) {
	v := fixture()
	h := httpapi.Handler(httpapi.UseCases{OwnerStats: app.NewOwnerStats(v), ConversationUsage: app.NewConversationUsage(v),
		RunUsage: app.NewRunUsage(v), ListRequests: app.NewListRequests(v), SiteStats: app.NewSiteStats(v)})
	get := func(p kernel.Principal) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/usage/site?"+dayRange, nil)
		req = req.WithContext(identity.WithPrincipal(req.Context(), p))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := get(kernel.Principal{Owner: "o-a"}); rec.Code != http.StatusForbidden || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("non-admin = %d %s; want 403", rec.Code, rec.Body)
	}
	rec := get(kernel.Principal{Owner: "o-a", Admin: true})
	var body struct {
		Rows []struct {
			Owner  string `json:"owner"`
			Model  string `json:"catalog_model_id"`
			Tokens struct {
				Input int64 `json:"input"`
			} `json:"tokens"`
		} `json:"rows"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Rows) != 2 {
		t.Fatalf("admin = %d %s; want both owners' rows", rec.Code, rec.Body)
	}
	got := map[string]int64{}
	for _, r := range body.Rows {
		got[r.Owner] = r.Tokens.Input
	}
	if got["o-a"] != 1 || got["o-b"] != 1000 {
		t.Fatalf("rows %+v", body.Rows)
	}
}
