package models

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	identityapp "github.com/mochyai/mochy/internal/identity/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// siteUsage is the three reads over fixed rows; it records the window
// usage was asked for.
type siteUsage struct {
	rows     []usageapp.SiteRow
	names    map[kernel.OwnerID]identityapp.Entry
	keys     map[modeldomain.ModelID]string
	from, to time.Time
}

func (s *siteUsage) Do(ctx context.Context, from, to time.Time) ([]usageapp.SiteRow, error) {
	if err := identity.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	s.from, s.to = from, to
	return s.rows, nil
}

func (s *siteUsage) Names(_ context.Context, _ []kernel.OwnerID) (map[kernel.OwnerID]identityapp.Entry, error) {
	return s.names, nil
}

func (s *siteUsage) Keys(_ context.Context, _ []modeldomain.ModelID) (map[modeldomain.ModelID]string, error) {
	return s.keys, nil
}

func (s *siteUsage) summary(t *testing.T, p kernel.Principal, query string) (int, string) {
	t.Helper()
	mux := http.NewServeMux()
	RegisterUsage(mux, Usage{Stats: s, Names: s, Keys: s}, logicalclock.New(time.Date(2026, 11, 10, 9, 30, 0, 0, time.UTC)),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodGet, "/v1/usage/summary"+query, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(identity.WithPrincipal(req.Context(), p)))
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

// The old summary read any window, usage reads at most MaxStatsSpan: a
// window with no start or wider than that keeps its last MaxStatsSpan,
// and a narrower one is asked for as given, widened to whole UTC hours.
func TestUsageSummaryWindow(t *testing.T) {
	admin := kernel.Principal{Owner: "a", Admin: true}
	to := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct{ name, query string }{
		{"no start", ""},
		{"wider", "?from=2024-01-01T00:00:00Z"},
	} {
		s := &siteUsage{}
		if code, body := s.summary(t, admin, c.query); code != http.StatusOK || body != "null" {
			t.Fatalf("%s: %d %s", c.name, code, body)
		}
		if !s.to.Equal(to) || !s.from.Equal(to.Add(-usageapp.MaxStatsSpan)) {
			t.Errorf("%s: asked [%v, %v), want the last %v before %v", c.name, s.from, s.to, usageapp.MaxStatsSpan, to)
		}
	}
	s := &siteUsage{}
	s.summary(t, admin, "?from=2026-11-01T08:15:00Z")
	if want := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC); !s.from.Equal(want) || !s.to.Equal(to) {
		t.Errorf("narrow: asked [%v, %v), want [%v, %v)", s.from, s.to, want, to)
	}
}

// A user is named by subject and display name, an owner with no account
// by its id; a model by its client key, one with no catalog row by its
// id. Rows of one (user, model) are one cell.
func TestUsageSummaryNames(t *testing.T) {
	s := &siteUsage{rows: []usageapp.SiteRow{
		{Owner: "u1", CatalogModelID: "m1", Counts: usagedomain.Counts{Completed: 1}, Tokens: usagedomain.Tokens{Input: 3}},
		{Owner: "u1", CatalogModelID: "m1", Counts: usagedomain.Counts{Failed: 1}, Tokens: usagedomain.Tokens{Output: 4}},
		{Owner: "u2", CatalogModelID: "gone", Counts: usagedomain.Counts{Completed: 1}, Tokens: usagedomain.Tokens{Input: 1}},
	}, names: map[kernel.OwnerID]identityapp.Entry{"u1": {Subject: "sub-1", DisplayName: "Ann"}},
		keys: map[modeldomain.ModelID]string{"m1": "gpt-x"}}
	code, body := s.summary(t, kernel.Principal{Owner: "a", Admin: true}, "")
	if code != http.StatusOK || !strings.HasPrefix(body, `[{"user_id":"sub-1","user_name":"Ann","model":"gpt-x","calls":2,"prompt_tokens":3,"completion_tokens":4,`) ||
		!strings.Contains(body, `{"user_id":"u2","user_name":"","model":"gone","calls":1,`) {
		t.Fatalf("summary = %d %s", code, body)
	}
	if code, body := s.summary(t, kernel.Principal{Owner: "u1"}, ""); code != http.StatusForbidden || body != `{"error":"admin access required"}` {
		t.Fatalf("non-admin = %d %s", code, body)
	}
}
