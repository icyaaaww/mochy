package data_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	memorytool "github.com/mochyai/mochy/internal/memory/tool"
	"github.com/mochyai/mochy/internal/store"
)

// summaryNaming makes the consolidation agent put into the summary's profile
// line which of the two owners' sessions it was shown, "both" being the
// leak.
func summaryNaming(f *fx) {
	f.models.consolidate = func(ctx context.Context, w *domain.Workspace, _ string) error {
		var seen []string
		for p, b := range w.Files() {
			for _, who := range []string{"alpha", "beta"} {
				if strings.HasPrefix(p, "rollout_summaries/") && strings.Contains(string(b), who+"-secret") && !slices.Contains(seen, who) {
					seen = append(seen, who)
				}
			}
		}
		slices.Sort(seen)
		return w.Write(ctx, domain.SummaryFile, []byte(summaryBy(strings.Join(seen, "+"))))
	}
}

// Memory is the owner's own: one user's sessions, learned facts, memory
// files, readiness, notes, tools, pinned context and reset never touch
// another user's rows or files. Two owners share one store, work queue and
// service; each file read goes to the cloud space of the owner it names, and
// the conversation store reports a crossing whenever a session is read by an
// owner it does not belong to.
func TestMemoryIsolatedPerOwner(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		alpha := newFx(t, db)
		beta := alpha.peer()
		summaryNaming(alpha)
		alpha.models.extract = func(inputs []string) (string, error) {
			raw, err := json.Marshal(map[string]string{"rollout_summary": "learned: " + strings.Join(inputs, ""), "rollout_slug": "slug"})
			return string(raw), err
		}
		for _, f := range []*fx{alpha, beta} {
			f.enable(true)
		}
		turn := func(f *fx, who string, n int) {
			f.userRun(kernel.BranchID(fmt.Sprintf("%s-%d", who, n)), kernel.RunID(fmt.Sprintf("run-%s-%d", who, n)), fmt.Sprintf("%s-secret-%d", who, n))
			f.drain()
		}
		// alpha learns two sessions, beta one, interleaved in time.
		turn(alpha, "alpha", 1)
		turn(beta, "beta", 1)
		alpha.advance(7 * time.Hour)
		turn(alpha, "alpha", 2)
		turn(beta, "beta", 2)
		alpha.advance(7 * time.Hour)
		turn(alpha, "alpha", 3)

		// Each owner's files hold their own sessions only.
		for _, tc := range []struct {
			f           *fx
			own, other  string
			wantRollups int
		}{{alpha, "alpha", "beta", 2}, {beta, "beta", "alpha", 1}} {
			files, _ := tc.f.cloud.List(tc.f.ctx(), tc.f.owner)
			for p := range files {
				body, _ := tc.f.cloud.get(p)
				if strings.Contains(body, tc.other) {
					t.Errorf("%s's file %s holds the other owner's text", tc.own, p)
				}
			}
			if r := rollouts(tc.f.cloud); len(r) != tc.wantRollups {
				t.Errorf("%s has rollout summaries %v, want %d", tc.own, r, tc.wantRollups)
			}
			if summary, ok := tc.f.cloud.get(domain.SummaryFile); !ok || !strings.Contains(summary, tc.own) || strings.Contains(summary, "+") {
				t.Errorf("%s's summary %q (present %v) was written from the wrong sessions", tc.own, summary, ok)
			}
		}
		// Readiness counts the owner's own consolidated sessions.
		for _, tc := range []struct {
			f     *fx
			count int
		}{{alpha, 2}, {beta, 1}} {
			if r, err := tc.f.svc.Readiness(tc.f.ctx(), tc.f.owner, 1); err != nil || !r.Ready || r.MaxThreadCount != tc.count {
				t.Errorf("readiness of %s = %+v, %v; want ready with %d sources", tc.f.owner, r, err, tc.count)
			}
		}
		if r, _ := beta.svc.Readiness(beta.ctx(), beta.owner, 2); r.Ready {
			t.Error("beta is ready on alpha's second source")
		}
		// A session's context is its owner's summary.
		if got := alpha.contribute("alpha-ctx", "run-ctx-a"); !strings.Contains(strings.Join(got, ""), "alpha") {
			t.Errorf("alpha's new session was shown %q", got)
		}
		if got := strings.Join(beta.contribute("beta-ctx", "run-ctx-b"), ""); !strings.Contains(got, "beta") || strings.Contains(got, "alpha") {
			t.Errorf("beta's new session was shown %q", got)
		}

		// The memory tools of one owner search and list only its files, and
		// a note one writes is not seen, nor in the way, of the other's.
		search := func(f *fx, query string) []string {
			resp, err := f.svc.Backend(f.owner).Search(f.ctx(), domain.SearchRequest{Queries: []string{query}})
			if err != nil {
				t.Fatalf("search %q: %v", query, err)
			}
			var paths []string
			for _, m := range resp.Matches {
				paths = append(paths, m.Path)
			}
			return paths
		}
		if got := search(alpha, "beta-secret"); len(got) != 0 {
			t.Errorf("alpha's search found beta's text in %v", got)
		}
		if got := search(alpha, "alpha-secret"); len(got) == 0 {
			t.Error("alpha's search found nothing of its own")
		}
		if got := search(beta, "alpha-secret"); len(got) != 0 {
			t.Errorf("beta's search found alpha's text in %v", got)
		}
		note := `{"filename":"2026-11-01T12-00-00-prefers-tabs.md","note":"alpha prefers tabs"}`
		for _, f := range []*fx{alpha, beta} {
			if _, err := memorytool.Run(f.ctx(), f.svc.Backend(f.owner), memorytool.AddNote, note); err != nil {
				t.Fatalf("note of %s: %v", f.owner, err)
			}
		}
		if _, err := alpha.svc.Backend(alpha.owner).Files.Read(alpha.ctx(), domain.NotesDir+"/2026-11-01T12-00-00-prefers-tabs.md"); err != nil {
			t.Errorf("alpha's own note: %v", err)
		}
		if got, _ := memorytool.Run(alpha.ctx(), alpha.svc.Backend(alpha.owner), memorytool.AddNote, note); !strings.Contains(got, "exists") {
			t.Errorf("a second note of the same name = %q, want the file-exists result", got)
		}

		// A reset empties the owner's root and state and nothing of the
		// other's; work queued for the other before it still runs after.
		beta.advance(7 * time.Hour)
		beta.userRun("beta-3", "run-beta-3", "beta-secret-3")
		alphaBefore, _ := alpha.cloud.rootState()
		epoch := func(f *fx) int64 { return state(f, func(r app.StateRepo) (int64, error) { return r.Epoch(f.owner) }) }
		alphaEpoch, betaEpoch := epoch(alpha), epoch(beta)
		if err := alpha.svc.Reset(alpha.ctx(), alpha.owner); err != nil {
			t.Fatal(err)
		}
		if files, err := alpha.cloud.List(alpha.ctx(), alpha.owner); err != nil || len(files) != 0 {
			t.Fatalf("alpha's root after its reset: %v, %v", files, err)
		}
		if len(alphaBefore) == 0 {
			t.Fatal("alpha had no files to reset")
		}
		if r, _ := alpha.svc.Readiness(alpha.ctx(), alpha.owner, 1); r.Ready || r.MaxThreadCount != 0 {
			t.Errorf("alpha is still ready after its reset: %+v", r)
		}
		if r, _ := beta.svc.Readiness(beta.ctx(), beta.owner, 1); !r.Ready || r.MaxThreadCount != 1 {
			t.Errorf("beta lost its readiness to alpha's reset: %+v", r)
		}
		if e := epoch(alpha); e <= alphaEpoch {
			t.Errorf("alpha's epoch %d did not move past %d by its reset", e, alphaEpoch)
		}
		if e := epoch(beta); e != betaEpoch {
			t.Errorf("beta's epoch moved from %d to %d by alpha's reset", betaEpoch, e)
		}
		beta.drain()
		if r := rollouts(beta.cloud); len(r) != 2 {
			t.Errorf("beta's queued work did not run after alpha's reset: rollout summaries %v", r)
		}
		if r := rollouts(alpha.cloud); len(r) != 0 {
			t.Errorf("alpha was relearned from beta's work: %v", r)
		}
		// One owner's switch is its own.
		if _, err := app.NewSettingsService(db, memorydata.Binder(db)).SetEnabled(alpha.ctx(), kernel.Principal{Owner: alpha.owner}, false); err != nil {
			t.Fatal(err)
		}
		if st, err := app.NewSettingsService(db, memorydata.Binder(db)).Get(beta.ctx(), kernel.Principal{Owner: beta.owner}); err != nil || !st.Enabled() {
			t.Errorf("beta's switch after alpha turned its own off: %+v, %v", st, err)
		}

		if n := alpha.src.crossings(); n != 0 {
			t.Errorf("the service read a session as an owner it does not belong to %d times", n)
		}
	})
}
