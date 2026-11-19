package data_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/usage/app"
	"github.com/mochyai/mochy/internal/usage/domain"
)

// testOwnerIsolation gives two owners the same tree and run ids; every view
// returns only the asking owner's data.
func testOwnerIsolation(t *testing.T, db store.DB) {
	u := wire(db)
	ctx := t.Context()
	ref := acquire(t, db, "iso/lease")
	for owner, in := range map[string]int64{"o-iso-a": 1, "o-iso-b": 50} {
		id := domain.RequestID("iso-" + owner)
		a := runAttr(owner, ref, "iso-run", "iso-run", "")
		a.TreeID = "iso-tree"
		must(t, "begin", u.begin.Do(ctx, app.BeginInput{RequestID: id, Lease: ref, Attribution: a}))
		must(t, "finish", u.finish.Do(ctx, app.FinishInput{RequestID: id, Usage: known(in, 0)}))
	}
	tree, err := u.st.Tree(ctx, "o-iso-a", "iso-tree")
	must(t, "tree", err)
	if len(tree) != 1 || tree[0].Tokens.Input != 1 {
		t.Fatalf("tree of a = %+v", tree)
	}
	for _, s := range []domain.Scope{domain.ScopeSelf, domain.ScopeLineage, domain.ScopeSubtree} {
		got, err := app.NewRunUsage(u.st).Do(ctx, "o-iso-a", "iso-run", s)
		must(t, "run", err)
		if got.Tokens.Input != 1 {
			t.Errorf("run %s of a = %+v, want input 1", s, got)
		}
	}
	if rows := hourly(t, u.st, "o-iso-a"); len(rows) != 1 || rows[0].Tokens.Input != 1 {
		t.Fatalf("hourly of a = %+v", rows)
	}
	reqs, _, err := u.st.Requests(ctx, "o-iso-a", app.Filter{From: t0.Add(-time.Hour), To: t0.Add(time.Hour)}, app.Cursor{}, 10)
	must(t, "requests", err)
	if len(reqs) != 1 || reqs[0].Attribution.Owner != "o-iso-a" {
		t.Fatalf("requests of a = %+v", reqs)
	}
}

func testRequestsPaging(t *testing.T, db store.DB) {
	u := wire(db)
	ctx := t.Context()
	ref := acquire(t, db, "page/lease")
	// Two records share each start time, so the cursor must break ties by id.
	for i := range 6 {
		u.clock.AdvanceTo(t0.Add(time.Duration(i/2) * time.Minute))
		id := domain.RequestID(fmt.Sprintf("page-%d", 5-i))
		a := attr("o-page", ref)
		if i%3 == 0 {
			a.Purpose = "compaction"
		}
		must(t, "begin", u.begin.Do(ctx, app.BeginInput{RequestID: id, Lease: ref, Attribution: a}))
	}
	// Order is (started_at, request_id): page-4 before page-5 at minute 0.
	want := []domain.RequestID{"page-4", "page-5", "page-2", "page-3", "page-0", "page-1"}
	f := app.Filter{From: t0, To: t0.Add(time.Hour)}
	list := app.NewListRequests(u.st)
	var got []domain.RequestID
	var c app.Cursor
	for pages := 0; ; pages++ {
		rows, next, err := list.Do(ctx, "o-page", f, c, 4)
		must(t, "list", err)
		for _, r := range rows {
			got = append(got, r.ID)
		}
		if next == (app.Cursor{}) {
			if pages != 1 {
				t.Fatalf("pages = %d, want 2", pages+1)
			}
			break
		}
		c = next
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("paged ids = %v, want %v", got, want)
	}
	for _, tc := range []struct {
		name string
		f    app.Filter
		want []domain.RequestID
	}{
		{"purpose", app.Filter{From: t0, To: t0.Add(time.Hour), Purpose: "compaction"}, []domain.RequestID{"page-5", "page-2"}},
		{"range", app.Filter{From: t0.Add(time.Minute), To: t0.Add(2 * time.Minute)}, []domain.RequestID{"page-2", "page-3"}},
		{"tree", app.Filter{From: t0, To: t0.Add(time.Hour), TreeID: "tree-none"}, nil},
		{"run", app.Filter{From: t0, To: t0.Add(time.Hour), RunID: kernel.RunID("run-1")}, want},
	} {
		rows, next, err := list.Do(ctx, "o-page", tc.f, app.Cursor{}, 200)
		must(t, tc.name, err)
		var ids []domain.RequestID
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		if fmt.Sprint(ids) != fmt.Sprint(tc.want) || next != (app.Cursor{}) {
			t.Errorf("%s = %v next %+v, want %v", tc.name, ids, next, tc.want)
		}
	}
}

// testSiteHourly: the site summary sums each owner's hours per catalog
// model inside the range, across owners.
func testSiteHourly(t *testing.T, db store.DB) {
	u := wire(db)
	ctx := t.Context()
	ref := acquire(t, db, "site/lease")
	for owner, in := range map[string]int64{"o-site-a": 3, "o-site-b": 40} {
		for i := range 2 {
			id := domain.RequestID(fmt.Sprintf("site-%s-%d", owner, i))
			must(t, "begin", u.begin.Do(ctx, app.BeginInput{RequestID: id, Lease: ref, Attribution: attr(owner, ref)}))
			must(t, "finish", u.finish.Do(ctx, app.FinishInput{RequestID: id, Usage: known(in, 1)}))
		}
	}
	hour := hourly(t, u.st, "o-site-a")[0].Hour
	rows, err := u.st.SiteHourly(ctx, hour, hour.Add(time.Hour))
	must(t, "site", err)
	got := map[kernel.OwnerID]app.SiteRow{}
	for _, r := range rows {
		got[r.Owner] = r
	}
	for owner, in := range map[kernel.OwnerID]int64{"o-site-a": 6, "o-site-b": 80} {
		if r := got[owner]; r.Tokens.Input != in || r.Counts.Completed != 2 || r.CatalogModelID == "" {
			t.Errorf("%s = %+v, want input %d over 2 requests", owner, r, in)
		}
	}
	rows, err = u.st.SiteHourly(ctx, hour.Add(time.Hour), hour.Add(2*time.Hour))
	must(t, "site next hour", err)
	for _, r := range rows {
		if r.Owner == "o-site-a" || r.Owner == "o-site-b" {
			t.Fatalf("next hour has %+v; want none of these owners", r)
		}
	}
}
