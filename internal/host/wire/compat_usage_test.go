package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	identitydata "github.com/mochyai/mochy/internal/identity/data"
	identitydomain "github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	usagedata "github.com/mochyai/mochy/internal/usage/data"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// GET /v1/usage/summary is old UsageHandler.summary: admin only, one cell
// per (user, model) of every user's usage, largest total first; from and
// to bound the hours read; no usage is null, as the old empty scan. A
// user is named by subject and display name; an owner with no account
// keeps its owner id and no name. A model is named by its catalog client
// key, as the old summary named it, and priced at the estimate's rate for
// that key; a model with no catalog row keeps its id and the default rate.
func TestCompatUsageSummary(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		g.do(t, "u4", http.MethodPost, "/v1/models", map[string]any{"id": "gpt-5.5", "name": "GPT"}).want(t, "model", http.StatusCreated)
		gpt, err := g.s.Model.Settings.ModelByKey(t.Context(), "u4", "gpt-5.5")
		if err != nil {
			t.Fatal(err)
		}
		hour := time.Now().UTC().Truncate(time.Hour)
		old := hour.Add(-48 * time.Hour)
		row := func(o kernel.OwnerID, at time.Time, model string, c usagedomain.Counts, tk usagedomain.Tokens) usagedomain.RollupDelta {
			return usagedomain.RollupDelta{Key: usagedomain.RollupKey{View: usagedomain.ViewOwnerHourly, Owner: o, Hour: at,
				CatalogModelID: model, ChannelID: "c"}, Counts: c, Tokens: tk}
		}
		if err := db.InTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return usagedata.Bind(tx).Rollups().Apply(ctx, []usagedomain.RollupDelta{
				row("u1", hour, "m-a", usagedomain.Counts{Completed: 2, Failed: 1}, usagedomain.Tokens{Input: 100, CachedInput: 40, CacheWrite: 5, Output: 20}),
				row("u1", old, "m-a", usagedomain.Counts{Completed: 1}, usagedomain.Tokens{Input: 10, Output: 1}),
				row("u1", hour, "m-b", usagedomain.Counts{Completed: 1, Open: 1}, usagedomain.Tokens{Input: 500, Output: 50}),
				row("u2", hour, "m-a", usagedomain.Counts{Completed: 9}, usagedomain.Tokens{Input: 9}),
				row("u3", hour, "m-a", usagedomain.Counts{Completed: 1}, usagedomain.Tokens{Input: 1}),
				row("u4", hour, string(gpt.ID), usagedomain.Counts{Completed: 1}, usagedomain.Tokens{Input: 150_000, Output: 50_000}),
			})
		}); err != nil {
			t.Fatal(err)
		}
		for owner, name := range map[kernel.OwnerID]string{"u1": "Ann", "u2": "Bob"} {
			ref := identitydomain.SubjectRef{Issuer: "https://idp.example", Subject: "sub-" + string(owner)}
			acc, ev, err := identitydomain.Register(ref, owner, name)
			if err != nil {
				t.Fatal(err)
			}
			if err := identitydata.NewAccounts(db).Create(t.Context(), acc, ev); err != nil {
				t.Fatal(err)
			}
		}
		get := func(p kernel.Principal, query string) (int, string) {
			req := httptest.NewRequest(http.MethodGet, "/v1/usage/summary"+query, nil)
			req = req.WithContext(identity.WithPrincipal(req.Context(), p))
			rec := httptest.NewRecorder()
			g.h.ServeHTTP(rec, req)
			return rec.Code, strings.TrimSpace(rec.Body.String())
		}
		if code, body := get(kernel.Principal{Owner: "u1"}, ""); code != http.StatusForbidden || body != `{"error":"admin access required"}` {
			t.Fatalf("non-admin = %d %s", code, body)
		}
		admin := kernel.Principal{Owner: "u9", Admin: true}
		// A model the estimate table lacks costs $2 per million tokens.
		usd := func(total int64) string {
			b, _ := json.Marshal(usagedomain.EstimateUSD("m-a", total))
			return string(b)
		}
		cellA := func(calls, prompt, out, cached, total int64) string {
			return fmt.Sprintf(`{"user_id":"sub-u1","user_name":"Ann","model":"m-a","calls":%d,"prompt_tokens":%d,"completion_tokens":%d,`+
				`"cached_tokens":%d,"cache_write_tokens":5,"total_tokens":%d,"avg_latency_ms":0,"failures":1,"cost_usd":%s}`,
				calls, prompt, out, cached, total, usd(total))
		}
		cellB := `{"user_id":"sub-u1","user_name":"Ann","model":"m-b","calls":1,"prompt_tokens":500,"completion_tokens":50,` +
			`"cached_tokens":0,"cache_write_tokens":0,"total_tokens":550,"avg_latency_ms":0,"failures":0,"cost_usd":` + usd(550) + `}`
		bob := `{"user_id":"sub-u2","user_name":"Bob","model":"m-a","calls":9,"prompt_tokens":9,"completion_tokens":0,` +
			`"cached_tokens":0,"cache_write_tokens":0,"total_tokens":9,"avg_latency_ms":0,"failures":0,"cost_usd":` + usd(9) + `}`
		// 200k tokens at $10 per million.
		known := `{"user_id":"u4","user_name":"","model":"gpt-5.5","calls":1,"prompt_tokens":150000,"completion_tokens":50000,` +
			`"cached_tokens":0,"cache_write_tokens":0,"total_tokens":200000,"avg_latency_ms":0,"failures":0,"cost_usd":2}`
		noAccount := `{"user_id":"u3","user_name":"","model":"m-a","calls":1,"prompt_tokens":1,"completion_tokens":0,` +
			`"cached_tokens":0,"cache_write_tokens":0,"total_tokens":1,"avg_latency_ms":0,"failures":0,"cost_usd":` + usd(1) + `}`
		for _, c := range []struct{ query, want string }{
			{"", "[" + known + "," + cellB + "," + cellA(4, 110, 21, 40, 131) + "," + bob + "," + noAccount + "]"},
			{"?from=" + hour.Add(-time.Hour).Format(time.RFC3339), "[" + known + "," + cellB + "," + cellA(3, 100, 20, 40, 120) + "," + bob + "," + noAccount + "]"},
			{"?from=bad&to=" + old.Add(30*time.Minute).Format(time.RFC3339), `[{"user_id":"sub-u1","user_name":"Ann","model":"m-a","calls":1,"prompt_tokens":10,"completion_tokens":1,` +
				`"cached_tokens":0,"cache_write_tokens":0,"total_tokens":11,"avg_latency_ms":0,"failures":0,"cost_usd":` + usd(11) + `}]`},
			{"?to=" + old.Add(-time.Hour).Format(time.RFC3339), "null"},
		} {
			if code, body := get(admin, c.query); code != http.StatusOK || body != c.want {
				t.Errorf("summary%s = %d %s\nwant %s", c.query, code, body, c.want)
			}
		}
	})
}
