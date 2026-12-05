package data_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

const (
	moveOld     = domain.LegacyGlobalDir + "/"
	moveNew     = domain.GlobalDir + "/"
	moveSection = "sections/work/cards/w.md"
)

var errMoveInjected = errors.New("injected cloud failure")

// moveVectors are the owner's vectors in scope as path -> section.
func moveVectors(t *testing.T, idx *memorydata.BlobVectorIndex, o kernel.OwnerID, scope string) map[string]string {
	t.Helper()
	hits, err := idx.Search(t.Context(), domain.VectorQuery{Owner: o, ScopeID: scope, Embedding: []float32{1, 0}, TopK: 100, MinScore: -2})
	must(t, "search vectors", err)
	out := map[string]string{}
	for _, h := range hits {
		out[h.RelPath] = h.Section
	}
	return out
}

func moveStats(f *fx, scope string) map[string]domain.CardStats {
	f.t.Helper()
	out := map[string]domain.CardStats{}
	f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
		list, err := r.V2.ListCardStats(f.owner, scope)
		for _, cs := range list {
			out[cs.RelPath] = cs
		}
		return err
	})
	return out
}

// Re-keying the global rows moves the scope's stats, vectors and summary
// baselines from the old directory to global/ and nothing else, and points
// the baseline summaries' links there; where the new path already has an
// entry it stays, and the old one is gone.
func TestMoveGlobalRowsRekeysOneScope(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		idx := memorydata.NewBlobVectorIndex(db)
		other := newOwner()
		const scope = domain.DefaultScopeID
		at := start
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			for _, key := range []struct {
				o     kernel.OwnerID
				scope string
			}{{f.owner, scope}, {other, scope}, {f.owner, "other-scope"}} {
				if err := r.V2.SetFrontpageHidden(key.o, key.scope, moveOld+"cards/a.md", true, at); err != nil {
					return err
				}
			}
			if _, err := r.V2.RecordCardRead(f.owner, scope, moveOld+"cards/b.md", "run-1", "call-1", at); err != nil {
				return err
			}
			// The new path of b already has a row: it stays.
			if err := r.V2.RecordCardCitation(f.owner, scope, moveNew+"cards/b.md", at); err != nil {
				return err
			}
			// "_" is a single-character wildcard in LIKE: a lookalike path must not move.
			if err := r.V2.SetFrontpageHidden(f.owner, scope, "xglobal/cards/c.md", true, at); err != nil {
				return err
			}
			return r.V2.SaveSummaryBaselines(f.owner, scope, 0,
				map[string]string{moveOld + "summary.md": "tok-old", moveNew + "summary.md": "tok-new", "sections/work/summary.md": "tok-w"},
				map[string]string{moveOld + "summary.md": "old text\n- [A](" + moveOld + "cards/a.md)", "sections/work/summary.md": "w text, see [A](" + moveOld + "cards/a.md)"})
		})
		for _, rec := range []domain.VectorRecord{
			{Owner: f.owner, ScopeID: scope, RelPath: moveOld + "cards/a.md", Section: domain.GlobalSectionID, Embedding: []float32{1, 0}},
			{Owner: f.owner, ScopeID: scope, RelPath: moveOld + "cards/b.md", Section: domain.GlobalSectionID, Embedding: []float32{1, 0}},
			{Owner: f.owner, ScopeID: scope, RelPath: moveNew + "cards/b.md", ContentToken: "kept", Section: domain.GlobalSectionID, Embedding: []float32{1, 0}},
			{Owner: f.owner, ScopeID: scope, RelPath: moveSection, Section: "work", Embedding: []float32{1, 0}},
			{Owner: other, ScopeID: scope, RelPath: moveOld + "cards/a.md", Section: domain.GlobalSectionID, Embedding: []float32{1, 0}},
		} {
			must(t, "upsert vector", idx.Upsert(t.Context(), rec))
		}

		var mismatch error
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			mismatch = r.V2.MoveGlobalRows(f.owner, scope, 7)
			return nil
		})
		if !errors.Is(mismatch, domain.ErrEpochMismatch) {
			t.Fatalf("move at a stale epoch = %v, want ErrEpochMismatch", mismatch)
		}
		if _, ok := moveStats(f, scope)[moveOld+"cards/a.md"]; !ok {
			t.Fatal("a move at a stale epoch changed the stats")
		}

		for range 2 { // a second move finds nothing left to move
			f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
				return r.V2.MoveGlobalRows(f.owner, scope, 0)
			})
		}

		stats := moveStats(f, scope)
		if got := slices.Sorted(maps.Keys(stats)); !slices.Equal(got, []string{moveNew + "cards/a.md", moveNew + "cards/b.md", "xglobal/cards/c.md"}) {
			t.Fatalf("stats paths = %v", got)
		}
		if !stats[moveNew+"cards/a.md"].FrontpageHidden {
			t.Fatal("the hidden flag did not move with its card")
		}
		if b := stats[moveNew+"cards/b.md"]; b.CitedCount != 1 || b.ReadCount != 0 {
			t.Fatalf("stats at the taken path = %+v, want the row already there", b)
		}
		if _, ok := moveStats(f, "other-scope")[moveOld+"cards/a.md"]; !ok {
			t.Fatal("another scope's stats moved")
		}
		var otherStats domain.CardStats
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) (err error) {
			otherStats, _, err = r.V2.GetCardStats(other, scope, moveOld+"cards/a.md")
			return err
		})
		if !otherStats.FrontpageHidden {
			t.Fatal("another owner's stats moved")
		}

		vecs := moveVectors(t, idx, f.owner, scope)
		want := map[string]string{moveNew + "cards/a.md": domain.GlobalSectionID, moveNew + "cards/b.md": domain.GlobalSectionID, moveSection: "work"}
		if len(vecs) != len(want) {
			t.Fatalf("vectors = %v, want %v", vecs, want)
		}
		for p, sec := range want {
			if vecs[p] != sec {
				t.Fatalf("vectors = %v, want %v", vecs, want)
			}
		}
		if _, ok := moveVectors(t, idx, other, scope)[moveOld+"cards/a.md"]; !ok {
			t.Fatal("another owner's vectors moved")
		}

		st := f.state()
		wantTok := map[string]string{moveNew + "summary.md": "tok-new", "sections/work/summary.md": "tok-w"}
		wantSum := map[string]string{moveNew + "summary.md": "old text\n- [A](" + moveNew + "cards/a.md)", "sections/work/summary.md": "w text, see [A](" + moveNew + "cards/a.md)"}
		if !mapsEqual(st.LastTokens, wantTok) || !mapsEqual(st.LastGeneratedSummaries, wantSum) {
			t.Fatalf("baselines = %v / %v, want %v / %v", st.LastTokens, st.LastGeneratedSummaries, wantTok, wantSum)
		}
	})
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// moveFx is an owner with memory on, real vectors, and the global part in the
// old directory as the previous release left it: cards (one linking another,
// one hidden from the frontpage, one that does not parse), a stray file, the
// summary with its baseline, stats, vectors, a section card linking into the
// old directory, and the legacy summary the first upgrade bridged from.
type moveFx struct {
	*fx
	idx    *memorydata.BlobVectorIndex
	inline string
}

func newMoveFx(t *testing.T, db store.DB, edit ...func(*domain.Config)) *moveFx {
	t.Helper()
	idx := memorydata.NewBlobVectorIndex(db)
	f := newFxWith(t, db, func(d app.Deps) app.Deps { d.Vectors = idx; return d }, edit...)
	f.enable(true)
	m := &moveFx{fx: f, idx: idx, inline: "# Me\n\n- Likes green tea"}
	card := func(id string, links ...string) domain.Card {
		c := editCard(id)
		c.Links = links
		return c
	}
	a, b, hidden := card("c-a", moveOld+"cards/b.md", moveSection), card("c-b"), card("c-h")
	f.putCard(moveOld+"cards/a.md", a)
	f.putCard(moveOld+"cards/b.md", b)
	f.putCard(moveOld+"cards/hidden.md", hidden)
	f.putFile(moveOld+"cards/bad.md", []byte("no frontmatter here\n"))
	f.putFile(moveOld+"notes.txt", []byte("free text\n"))
	f.putFile(domain.SummaryFile, []byte("The legacy summary.\n"))
	f.putCard(moveSection, card("c-w", moveOld+"cards/a.md"))
	summary := domain.RenderSummary(m.inline, []domain.CardEntry{
		{RelPath: moveOld + "cards/a.md", Card: a}, {RelPath: moveOld + "cards/b.md", Card: b},
	}, domain.SummaryMaxTokens, domain.SummaryMaxLines)
	f.putFile(moveOld+"summary.md", []byte(summary))
	_, tok, err := f.clouds.Read(f.ctx(), f.owner, moveOld+"summary.md")
	must(t, "read old summary", err)
	f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
		if err := r.V2.SetFrontpageHidden(f.owner, domain.DefaultScopeID, moveOld+"cards/hidden.md", true, start); err != nil {
			return err
		}
		if _, err := r.V2.RecordCardRead(f.owner, domain.DefaultScopeID, moveOld+"cards/a.md", "run-1", "call-1", start); err != nil {
			return err
		}
		return r.V2.SaveSummaryBaselines(f.owner, domain.DefaultScopeID, 0,
			map[string]string{moveOld + "summary.md": tok}, map[string]string{moveOld + "summary.md": summary})
	})
	must(t, "upsert vector", idx.Upsert(f.ctx(), domain.VectorRecord{Owner: f.owner, ScopeID: domain.DefaultScopeID,
		RelPath: moveOld + "cards/a.md", Section: domain.GlobalSectionID, Embedding: []float32{1, 0}}))
	return m
}

func (m *moveFx) maintain() workdomain.Outcome {
	m.t.Helper()
	return m.svc.Maintain(m.ctx(), workapp.AttemptInput{Payload: m.task(app.Task{})})
}

// cleanup runs a cleanup job, the job that does least besides settling the
// layout.
func (m *moveFx) cleanup(t app.Task) workdomain.Outcome {
	m.t.Helper()
	return m.svc.Cleanup(m.ctx(), workapp.AttemptInput{Payload: m.task(t)})
}

// task is t's payload for the owner's default scope at its current epoch.
func (m *moveFx) task(t app.Task) []byte {
	m.t.Helper()
	t.Owner, t.ScopeID, t.Epoch = m.owner, domain.DefaultScopeID, m.state().ResetEpoch
	payload, err := json.Marshal(t)
	must(m.t, "encode task", err)
	return payload
}

// wantMoved checks that nothing is left in the old directory and everything
// the global part had is at its new path.
func (m *moveFx) wantMoved() {
	t := m.t
	t.Helper()
	if left := upgradeFiles(m.fx, moveOld); len(left) != 0 {
		t.Fatalf("left in the old directory: %v", left)
	}
	a := upgradeCard(m.fx, moveNew+"cards/a.md")
	if !slices.Equal(a.Links, []string{moveNew + "cards/b.md", moveSection}) {
		t.Fatalf("moved card links = %v", a.Links)
	}
	if w := upgradeCard(m.fx, moveSection); !slices.Equal(w.Links, []string{moveNew + "cards/a.md"}) {
		t.Fatalf("section card links = %v", w.Links)
	}
	for p, want := range map[string]string{moveNew + "cards/bad.md": "no frontmatter here\n", moveNew + "notes.txt": "free text\n"} {
		if got, _ := m.file(p); got != want {
			t.Fatalf("%s = %q, want it moved as it was", p, got)
		}
	}
	upgradeCard(m.fx, moveNew+"cards/b.md")
	upgradeCard(m.fx, moveNew+"cards/hidden.md")

	sum := editSummary(m.fx, domain.GlobalSummaryRelPath)
	if inline, _ := domain.SplitSummary(sum); strings.TrimSpace(inline) != m.inline {
		t.Fatalf("global summary inline = %q, want the old one", inline)
	}
	if strings.Contains(sum, domain.LegacyGlobalDir) || strings.Contains(sum, "legacy summary") {
		t.Fatalf("global summary keeps an old path or took the legacy summary:\n%s", sum)
	}
	if !editLinked(sum, moveNew+"cards/a.md") || !editLinked(sum, moveNew+"cards/b.md") || editLinked(sum, moveNew+"cards/hidden.md") {
		t.Fatalf("global Active Cards not regenerated on the new paths, hidden card kept off:\n%s", sum)
	}
	editAssertBaseline(m.fx, domain.GlobalSummaryRelPath)
	st := m.state()
	for p := range st.LastTokens {
		if strings.HasPrefix(p, moveOld) {
			t.Fatalf("baseline still keyed by %s", p)
		}
	}

	stats := moveStats(m.fx, domain.DefaultScopeID)
	if !stats[moveNew+"cards/hidden.md"].FrontpageHidden || stats[moveNew+"cards/a.md"].ReadCount != 1 {
		t.Fatalf("stats did not move with their cards: %+v", stats)
	}
	for p := range stats {
		if strings.HasPrefix(p, moveOld) {
			t.Fatalf("stats still keyed by %s", p)
		}
	}
	if vecs := moveVectors(t, m.idx, m.owner, domain.DefaultScopeID); len(vecs) != 1 || vecs[moveNew+"cards/a.md"] != domain.GlobalSectionID {
		t.Fatalf("vectors = %v, want the card's at its new path in the global section", vecs)
	}

	if diffs := editAbsorb(m.fx); len(diffs) != 0 {
		t.Fatalf("the move reads as an owner's edit: %v", diffs)
	}
	editAssertBaseline(m.fx, domain.GlobalSummaryRelPath)
}

// The first maintenance pass after the rename moves the global part out of
// the old directory whole, and a later pass has nothing left to do.
func TestGlobalMoveCarriesTheOldLayout(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		m := newMoveFx(t, db)
		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("maintain = %+v", out)
		}
		m.wantMoved()

		m.cloud.mu.Lock()
		writes := len(m.cloud.written)
		m.cloud.mu.Unlock()
		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("second maintain = %+v", out)
		}
		m.cloud.mu.Lock()
		again := m.cloud.written[writes:]
		m.cloud.mu.Unlock()
		if len(again) != 0 {
			t.Fatalf("a pass after the move wrote %v", again)
		}
		m.wantMoved()
	})
}

// A pass that fails partway fails the maintenance round, and a later pass
// finishes the move: before any source is deleted it starts over, and after
// some are it moves the rest.
func TestGlobalMoveFinishesAfterAFailedPass(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		m := newMoveFx(t, db)
		failOn := func(op, p string) {
			m.cloud.mu.Lock()
			defer m.cloud.mu.Unlock()
			m.cloud.fail = func(gotOp, gotP string) error {
				if gotOp == op && gotP == p {
					return errMoveInjected
				}
				return nil
			}
		}

		failOn("write", moveNew+"cards/hidden.md")
		if out := m.maintain(); out.Kind != workdomain.OutcomeFailed {
			t.Fatalf("maintain with a failed copy = %+v, want failed", out)
		}
		if left := upgradeFiles(m.fx, moveOld); len(left) != 6 {
			t.Fatalf("a failed copy deleted sources: %v left", left)
		}

		failOn("delete", moveOld+"cards/hidden.md")
		if out := m.maintain(); out.Kind != workdomain.OutcomeFailed {
			t.Fatalf("maintain with a failed delete = %+v, want failed", out)
		}
		if left := upgradeFiles(m.fx, moveOld); len(left) == 0 || len(left) == 6 {
			t.Fatalf("after a failed delete %v are left, want some", left)
		}

		failOn("", "")
		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("maintain after the failures = %+v", out)
		}
		m.wantMoved()
	})
}

// On the desktop's disk the move leaves no old directory behind, and the
// summary's baseline (a content hash there) holds across the copy.
func TestGlobalMoveOnLocalDiskRemovesTheOldDirectory(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		root := filepath.Join(t.TempDir(), "memories")
		local, err := memorydata.NewLocal(root)
		must(t, "local root", err)
		f := newFxWith(t, db, func(d app.Deps) app.Deps { d.Cloud = local; return d })
		f.enable(true)
		card, err := domain.FormatCard(editCard("c-a"))
		must(t, "format card", err)
		must(t, "write card", local.Write(f.ctx(), f.owner, moveOld+"cards/a.md", card, ""))
		summary := domain.RenderSummary("- Likes tea", []domain.CardEntry{{RelPath: moveOld + "cards/a.md", Card: editCard("c-a")}},
			domain.SummaryMaxTokens, domain.SummaryMaxLines)
		must(t, "write summary", local.Write(f.ctx(), f.owner, moveOld+"summary.md", []byte(summary), ""))
		_, tok, err := local.Read(f.ctx(), f.owner, moveOld+"summary.md")
		must(t, "read summary", err)
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SaveSummaryBaselines(f.owner, domain.DefaultScopeID, 0,
				map[string]string{moveOld + "summary.md": tok}, map[string]string{moveOld + "summary.md": summary})
		})

		m := &moveFx{fx: f}
		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("maintain = %+v", out)
		}
		if _, err := os.Stat(filepath.Join(root, domain.LegacyGlobalDir)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("old directory on disk: %v", err)
		}
		got, tok, err := local.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read moved summary", err)
		if !editLinked(string(got), moveNew+"cards/a.md") || !strings.Contains(string(got), "- Likes tea") {
			t.Fatalf("moved summary:\n%s", got)
		}
		if st := f.state(); st.LastTokens[domain.GlobalSummaryRelPath] != tok || st.LastGeneratedSummaries[domain.GlobalSummaryRelPath] != string(got) {
			t.Fatalf("baseline does not match the moved summary: %+v", st)
		}
		diffs, err := f.svc.AbsorbManualEdits(f.ctx(), f.owner, domain.DefaultScopeID, f.state().ResetEpoch)
		must(t, "absorb", err)
		if len(diffs) != 0 {
			t.Fatalf("the move reads as an owner's edit: %v", diffs)
		}
	})
}

// An owner's edits to the old summary that no pass absorbed yet survive the
// move as they were: a link the owner removed hides its card at the new
// path, and an inline change still reaches the librarian, now as an edit of
// global/summary.md.
func TestGlobalMoveKeepsPendingSummaryEdits(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		m := newMoveFx(t, db)
		old, _ := m.file(moveOld + "summary.md")
		edited := strings.Replace(editDropLink(m.fx, old, moveOld+"cards/b.md"), "- Likes green tea", "- Likes black tea", 1)
		m.putFile(moveOld+"summary.md", []byte(edited))

		if out := m.cleanup(app.Task{}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("cleanup = %+v", out)
		}
		if left := upgradeFiles(m.fx, moveOld); len(left) != 0 {
			t.Fatalf("left in the old directory: %v", left)
		}
		diffs := editAbsorb(m.fx)
		if len(diffs) != 1 || !strings.HasPrefix(diffs[0], "File: "+domain.GlobalSummaryRelPath+"\n") ||
			!strings.Contains(diffs[0], "black tea") || strings.Contains(diffs[0], domain.LegacyGlobalDir) {
			t.Fatalf("explicit diffs = %q, want the owner's inline change to the global summary", diffs)
		}
		if !moveStats(m.fx, domain.DefaultScopeID)[moveNew+"cards/b.md"].FrontpageHidden {
			t.Fatal("the card whose link the owner removed is not hidden at its new path")
		}
		sum := editSummary(m.fx, domain.GlobalSummaryRelPath)
		if !editLinked(sum, moveNew+"cards/a.md") || editLinked(sum, moveNew+"cards/b.md") || strings.Contains(sum, moveOld) {
			t.Fatalf("global summary after the move:\n%s", sum)
		}
	})
}

// A branch judged untrusted before the first maintenance pass has its cards
// retracted from the old directory too: the job settles the layout first,
// and the card does not come back with the move.
func TestRetractionBeforeTheFirstMaintenanceReachesOldCards(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		m := newMoveFx(t, db)
		c := editCard("c-t")
		c.Sources = []domain.CardSource{{BranchID: "b-bad"}}
		m.putCard(moveOld+"cards/tainted.md", c)

		if out := m.cleanup(app.Task{Retract: "b-bad"}); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("cleanup = %+v", out)
		}
		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("maintain = %+v", out)
		}
		for _, p := range []string{moveOld + "cards/tainted.md", moveNew + "cards/tainted.md"} {
			if _, ok := m.file(p); ok {
				t.Fatalf("retracted card at %s", p)
			}
		}
		m.wantMoved()
	})
}

// After a rollback the previous release writes the old directory again, and
// the next pass moves what it wrote; a file the move already put at its new
// path wins over a later one at the old path.
func TestGlobalMoveAgainAfterARollback(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		m := newMoveFx(t, db)
		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("maintain = %+v", out)
		}
		m.wantMoved()

		// The previous release bridges the legacy summary into the old
		// directory again, with its baseline, and writes a card there.
		m.putFile(moveOld+"summary.md", []byte("The legacy summary.\n"))
		m.putCard(moveOld+"cards/new.md", editCard("c-new"))
		_, tok, err := m.clouds.Read(m.ctx(), m.owner, moveOld+"summary.md")
		must(t, "read bridged summary", err)
		st := m.state()
		tokens, sums := maps.Clone(st.LastTokens), maps.Clone(st.LastGeneratedSummaries)
		tokens[moveOld+"summary.md"], sums[moveOld+"summary.md"] = tok, "The legacy summary.\n"
		m.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			return r.V2.SaveSummaryBaselines(m.owner, domain.DefaultScopeID, st.ResetEpoch, tokens, sums)
		})

		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("maintain after the rollback = %+v", out)
		}
		upgradeCard(m.fx, moveNew+"cards/new.md")
		m.wantMoved()
	})
}

// With vector recall on and a legacy note still to import, the global cards
// keep their vectors at the new paths: the import's vector sync runs after
// the move, never between the files and their rows.
func TestGlobalMoveKeepsVectorsAcrossALegacyImport(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		m := newMoveFx(t, db, func(cfg *domain.Config) { cfg.VectorPreRecall = true })
		m.putFile("extensions/ad_hoc/notes/n.md", []byte("A note from the old release.\n"))
		if out := m.maintain(); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("maintain = %+v", out)
		}
		vecs := moveVectors(t, m.idx, m.owner, domain.DefaultScopeID)
		for _, p := range []string{moveNew + "cards/a.md", moveNew + "cards/b.md"} {
			if vecs[p] != domain.GlobalSectionID {
				t.Fatalf("vectors = %v, want %s in the global section", vecs, p)
			}
		}
		for p := range vecs {
			if strings.HasPrefix(p, moveOld) {
				t.Fatalf("vector still keyed by %s", p)
			}
		}
	})
}
