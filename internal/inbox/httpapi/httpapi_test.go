package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/inbox/httpapi"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit"
)

type fakeTx struct{ store.TxSeal }

func (fakeTx) OnCommit(func())       {}
func (fakeTx) Done() <-chan struct{} { return nil }

// fake implements the outbound ports WithdrawItem and ListTurns call; seen
// records the argument of the last repository call.
type fake struct {
	app.ItemRepo
	app.Reader
	err   error
	byID  map[domain.ItemID]domain.Item
	items []domain.Item
	seen  string
}

func (f *fake) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, _ ...store.TxOption) error {
	return fn(ctx, fakeTx{})
}

func (f *fake) Publish(context.Context, app.Fact) error { return nil }

func (f *fake) Get(_ context.Context, id domain.ItemID) (domain.Item, int64, error) {
	f.seen = string(id)
	if f.err != nil {
		return domain.Item{}, 0, f.err
	}
	it, ok := f.byID[id]
	if !ok {
		return domain.Item{}, 0, fmt.Errorf("%w: item %s", app.ErrNotFound, id)
	}
	return it, 1, nil
}

func (f *fake) Save(context.Context, domain.Item, int64) error { return f.err }

func (f *fake) Turns(_ context.Context, o kernel.OwnerID, b kernel.BranchID, _ domain.IdempotencyKey) ([]domain.Item, error) {
	f.seen = fmt.Sprintf("%s %s", o, b)
	return f.items, f.err
}

func serve(f *fake, method, path, body string, authed bool) *httptest.ResponseRecorder {
	deps := app.Deps{
		Tx: f,
		Bind: func(store.Tx, app.FactSink) app.Repos {
			return app.Repos{Items: f, Facts: f}
		},
	}
	// o1's b1 is the one branch listed.
	branches := actapp.NewBranchAccess(fakeReadDB{}, actapp.NewGetSessions(func(_ store.Snapshot, q actapp.SessionPage) ([]actapp.SessionEntry, error) {
		if q.Owner == "o1" && q.Branch == "b1" {
			return []actapp.SessionEntry{{Branch: q.Branch}}, nil
		}
		return nil, nil
	}))
	mux := http.NewServeMux()
	httpapi.Register(mux, httpapi.UseCases{
		Withdraw: app.NewWithdrawItem(deps),
		Turns:    app.NewListTurns(f),
	}, branches)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if authed {
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: "o1"}))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

var t0 = time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)

func sampleItem(t *testing.T, owner kernel.OwnerID, claimed bool) domain.Item {
	it, _, err := domain.NewItem("it1", "b1", owner, domain.Turn, domain.Queued, domain.Content{Text: "hi"}, "k1", t0)
	if err != nil {
		t.Fatal(err)
	}
	if claimed {
		if err := it.Claim("r1", domain.Admission); err != nil {
			t.Fatal(err)
		}
	}
	return it
}

func TestRoutes(t *testing.T) {
	withdrawn := sampleItem(t, "o1", false)
	if _, changed, err := withdrawn.Withdraw(); err != nil || !changed {
		t.Fatalf("withdraw: changed %v, err %v", changed, err)
	}
	pending := map[domain.ItemID]domain.Item{"it1": sampleItem(t, "o1", false)}
	foreign := map[domain.ItemID]domain.Item{"it1": sampleItem(t, "o2", false)}
	claimed := map[domain.ItemID]domain.Item{"it1": sampleItem(t, "o1", true)}
	for _, c := range []struct {
		name, method, path, body string
		authed                   bool
		f                        fake
		code                     int
		seen                     string
		inBody                   []string
	}{
		{name: "unauthenticated", method: "GET", path: "/branches/b1/inbox", code: 401},
		{name: "withdraw", method: "DELETE", path: "/inbox/it1", authed: true,
			f: fake{byID: pending}, code: 204, seen: "it1"},
		{name: "repeat withdrawal", method: "DELETE", path: "/inbox/it1", authed: true,
			f: fake{byID: map[domain.ItemID]domain.Item{"it1": withdrawn}}, code: 204, seen: "it1"},
		{name: "withdraw foreign", method: "DELETE", path: "/inbox/it1", authed: true,
			f: fake{byID: foreign}, code: 404, seen: "it1"},
		{name: "withdraw claimed", method: "DELETE", path: "/inbox/it1", authed: true,
			f: fake{byID: claimed}, code: 409, seen: "it1"},
		{name: "bad id", method: "DELETE", path: "/inbox/a:b", authed: true, code: 400},
		{name: "empty queue", method: "GET", path: "/branches/b1/inbox", authed: true, code: 200,
			seen: "o1 b1", inBody: []string{`"items":[]`}},
		{name: "unlisted branch", method: "GET", path: "/branches/b9/inbox", authed: true, code: 404},
		{name: "internal", method: "DELETE", path: "/inbox/it1", authed: true,
			f: fake{err: errors.New("db password leaked")}, code: 500, seen: "it1",
			inBody: []string{"Internal Server Error"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			logs := testkit.CaptureLogs(t)
			f := c.f
			rec := serve(&f, c.method, c.path, c.body, c.authed)
			logged := logs.String()
			if c.code == 500 && (strings.Count(logged, "\n") != 1 || !strings.Contains(logged, c.path) ||
				!strings.Contains(logged, c.f.err.Error())) {
				t.Fatalf("log = %q, want one line with the path and the cause", logged)
			}
			if c.code != 500 && logged != "" {
				t.Fatalf("a %d was logged: %s", c.code, logged)
			}
			if rec.Code != c.code || f.seen != c.seen {
				t.Fatalf("%s %s = %d (seen %q), want %d (seen %q): %s", c.method, c.path, rec.Code, f.seen,
					c.code, c.seen, rec.Body)
			}
			for _, w := range c.inBody {
				if !strings.Contains(rec.Body.String(), w) {
					t.Fatalf("body %s lacks %s", rec.Body, w)
				}
			}
			if strings.Contains(rec.Body.String(), "password") {
				t.Fatalf("internal error leaked: %s", rec.Body)
			}
		})
	}
}

func TestQueueBody(t *testing.T) {
	f := fake{items: []domain.Item{sampleItem(t, "o1", false)}}
	rec := serve(&f, "GET", "/branches/b1/inbox", "", true)
	for _, w := range []string{`"item":"it1"`, `"branch":"b1"`, `"deliver":"run_end"`, `"status":"queued"`, `"message":{"text":"hi"}`} {
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), w) {
			t.Fatalf("%d %s lacks %s", rec.Code, rec.Body, w)
		}
	}
	if strings.Contains(rec.Body.String(), `"id":`) || strings.Contains(rec.Body.String(), `"content":`) {
		t.Fatalf("legacy fields leaked in %s", rec.Body)
	}
}
