package data_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// Manual edits to a markerless summary.md persist: the service tells a user's
// edit apart from its own last render only by the stored baseline (token and
// full text in memory_state), never by comment markers in the file.

const editSection = "proj"

func editCard(id string) domain.Card {
	return domain.Card{ID: id, Title: "Title " + id, Summary: "summary of " + id,
		Origin: domain.OriginBackground, UpdatedAt: start, Body: "body of " + id}
}

// editPutCards writes one card per id under prefix and returns their paths.
func editPutCards(f *fx, prefix string, ids ...string) []string {
	f.t.Helper()
	var rels []string
	for _, id := range ids {
		rel := prefix + id + ".md"
		f.putCard(rel, editCard("c-"+id))
		rels = append(rels, rel)
	}
	return rels
}

func editSectionCardsPrefix(sec string) string {
	return domain.SectionsPrefix + sec + "/" + domain.CardsSubdir + "/"
}

func editRefresh(f *fx, sec string) {
	f.t.Helper()
	must(f.t, "refresh "+sec, f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, sec, f.state().ResetEpoch))
}

func editAbsorb(f *fx) []string {
	f.t.Helper()
	diffs, err := f.svc.AbsorbManualEdits(f.ctx(), f.owner, domain.DefaultScopeID, f.state().ResetEpoch)
	must(f.t, "absorb", err)
	return diffs
}

// editSummary is the summary at p; the test fails when it is absent.
func editSummary(f *fx, p string) string {
	f.t.Helper()
	got, ok := f.file(p)
	if !ok {
		f.t.Fatalf("%s is absent", p)
	}
	return got
}

// editLinked reports whether summary links rel under ## Active Cards.
func editLinked(summary, rel string) bool {
	_, active := domain.SplitSummary(summary)
	return slices.Contains(active, rel)
}

// editDropLink removes the Active Cards line linking rel.
func editDropLink(f *fx, summary, rel string) string {
	f.t.Helper()
	var kept []string
	dropped := false
	for line := range strings.SplitSeq(summary, "\n") {
		if strings.Contains(line, "]("+rel+")") {
			dropped = true
			continue
		}
		kept = append(kept, line)
	}
	if !dropped {
		f.t.Fatalf("no link line for %s in:\n%s", rel, summary)
	}
	return strings.Join(kept, "\n")
}

func editHidden(f *fx, rel string) bool {
	f.t.Helper()
	var st domain.CardStats
	var found bool
	f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) (err error) {
		st, found, err = r.V2.GetCardStats(f.owner, domain.DefaultScopeID, rel)
		return err
	})
	return found && st.FrontpageHidden
}

// editAssertBaseline requires memory_state's baseline for p to equal the file
// now on disk, both its token and its full text.
func editAssertBaseline(f *fx, p string) {
	f.t.Helper()
	body, tok, err := f.clouds.Read(f.ctx(), f.owner, p)
	must(f.t, "read "+p, err)
	st := f.state()
	if st.LastTokens[p] != tok || st.LastGeneratedSummaries[p] != string(body) {
		f.t.Fatalf("baseline for %s = (%q, %q), file = (%q, %q)", p, st.LastTokens[p], st.LastGeneratedSummaries[p], tok, body)
	}
}

func editNoMarkers(f *fx, summary string) {
	f.t.Helper()
	if strings.Contains(summary, "<!--") {
		f.t.Fatalf("summary carries comment markers:\n%s", summary)
	}
}

// Deleting an Active Cards link hides that card from the frontpage for good:
// the card file stays, and neither later refreshes nor card rewrites put the
// link back.
func TestManualEditLinkDeletionHidesCard(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha", "beta")
		editRefresh(f, domain.GlobalSectionID)
		sum := editSummary(f, domain.GlobalSummaryRelPath)
		editNoMarkers(f, sum)
		if !editLinked(sum, rels[0]) || !editLinked(sum, rels[1]) {
			t.Fatalf("baseline summary misses a card:\n%s", sum)
		}

		f.putFile(domain.GlobalSummaryRelPath, []byte(editDropLink(f, sum, rels[0])))
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("a link deletion produced inline diffs %q", diffs)
		}
		if !editHidden(f, rels[0]) {
			t.Fatal("deleted link's card is not frontpage_hidden")
		}
		if editHidden(f, rels[1]) {
			t.Fatal("kept link's card became frontpage_hidden")
		}
		if _, ok := f.file(rels[0]); !ok {
			t.Fatal("hiding a link deleted the card file")
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)

		// Later maintenance: the hidden card is rewritten as fresh, a new card
		// arrives, time passes; every refresh must still leave it off.
		f.advance(time.Hour)
		c := editCard("c-alpha")
		c.UpdatedAt = f.clock.Now()
		f.putCard(rels[0], c)
		gamma := editPutCards(f, domain.GlobalCardsPrefix, "gamma")[0]
		for range 3 {
			editRefresh(f, domain.GlobalSectionID)
			if diffs := editAbsorb(f); len(diffs) != 0 {
				t.Fatalf("unchanged summary produced diffs %q", diffs)
			}
			f.advance(24 * time.Hour)
		}
		sum = editSummary(f, domain.GlobalSummaryRelPath)
		editNoMarkers(f, sum)
		if editLinked(sum, rels[0]) {
			t.Fatalf("hidden card came back:\n%s", sum)
		}
		if !editLinked(sum, rels[1]) || !editLinked(sum, gamma) {
			t.Fatalf("visible cards missing:\n%s", sum)
		}
	})
}

// Editing or deleting an inline fact line hands consolidation an explicit
// diff and leaves the user's text and the baseline alone: every pass reports
// the correction again until a librarian run that got it succeeds, whose
// cleanup refreshes the summary, keeps the user's text and moves the baseline.
func TestManualEditInlineFactsReturnDiff(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		f.putFile(domain.GlobalSummaryRelPath, []byte("- Lives in Paris\n- Prefers tea\n- Works remotely\n"))
		editRefresh(f, domain.GlobalSectionID)
		sum := editSummary(f, domain.GlobalSummaryRelPath)
		if !strings.Contains(sum, "- Prefers tea") || !editLinked(sum, rels[0]) {
			t.Fatalf("baseline summary:\n%s", sum)
		}

		edited := strings.Replace(sum, "- Lives in Paris\n", "- Lives in Berlin\n", 1)
		edited = strings.Replace(edited, "- Prefers tea\n", "", 1)
		f.putFile(domain.GlobalSummaryRelPath, []byte(edited))

		diffs := editAbsorb(f)
		if len(diffs) != 1 {
			t.Fatalf("diffs = %q, want one", diffs)
		}
		d := diffs[0]
		for _, want := range []string{domain.GlobalSummaryRelPath, "- - Lives in Paris", "- - Prefers tea", "+ - Lives in Berlin"} {
			if !strings.Contains(d, want) {
				t.Fatalf("diff misses %q:\n%s", want, d)
			}
		}
		if strings.Contains(d, "Works remotely") {
			t.Fatalf("diff reports an untouched line:\n%s", d)
		}

		if sum = editSummary(f, domain.GlobalSummaryRelPath); sum != edited {
			t.Fatalf("absorb rewrote an unconsolidated edit:\n%s", sum)
		}
		if again := editAbsorb(f); len(again) != 1 || again[0] != d {
			t.Fatalf("second absorb before consolidation = %q, want the same diff", again)
		}

		must(t, "refresh after consolidation", f.svc.RefreshSummaries(f.ctx(), f.owner, domain.DefaultScopeID, f.state().ResetEpoch))
		sum = editSummary(f, domain.GlobalSummaryRelPath)
		editNoMarkers(f, sum)
		inline, _ := domain.SplitSummary(sum)
		if inline != "- Lives in Berlin\n- Works remotely" {
			t.Fatalf("refreshed inline = %q, want the user's edit", inline)
		}
		if !editLinked(sum, rels[0]) {
			t.Fatalf("an inline edit dropped an Active Cards link:\n%s", sum)
		}
		if editHidden(f, rels[0]) {
			t.Fatal("an inline edit hid a card")
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
		if again := editAbsorb(f); len(again) != 0 {
			t.Fatalf("absorb after consolidation diffs = %q, want none", again)
		}
	})
}

// Deleting a summary that had a baseline asks for it to be rebuilt from the
// cards.
func TestManualEditWholeFileDeleteRegenerates(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha", "beta")
		editRefresh(f, domain.GlobalSectionID)
		_, tok, err := f.clouds.Read(f.ctx(), f.owner, domain.GlobalSummaryRelPath)
		must(t, "read summary", err)
		must(t, "delete summary", f.clouds.Delete(f.ctx(), f.owner, domain.GlobalSummaryRelPath, tok))

		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("whole-file delete produced diffs %q", diffs)
		}
		sum := editSummary(f, domain.GlobalSummaryRelPath)
		editNoMarkers(f, sum)
		for _, rel := range rels {
			if !editLinked(sum, rel) {
				t.Fatalf("regenerated summary misses %s:\n%s", rel, sum)
			}
			if editHidden(f, rel) {
				t.Fatalf("whole-file delete hid %s", rel)
			}
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
	})
}

// A summary the service has no baseline for becomes the baseline as it is:
// it is never overwritten blind.
func TestManualEditNoBaselineAbsorbsAsIs(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		secRel := editPutCards(f, editSectionCardsPrefix(editSection), "delta")[0]
		const global = "# Me\n\n- Handwritten fact\n\n## Active Cards\n- [Old](global/cards/gone.md) — stale\n"
		secPath := domain.SummaryRelPathOfSection(editSection)
		const section = "Section notes only\n"
		f.putFile(domain.GlobalSummaryRelPath, []byte(global))
		f.putFile(secPath, []byte(section))

		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("absorbing without a baseline produced diffs %q", diffs)
		}
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != global {
			t.Fatalf("global summary overwritten:\n%s", got)
		}
		if got := editSummary(f, secPath); got != section {
			t.Fatalf("section summary overwritten:\n%s", got)
		}
		if editHidden(f, secRel) || editHidden(f, "global/cards/gone.md") {
			t.Fatal("absorbing a baseline hid a card")
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
		editAssertBaseline(f, secPath)
		if again := editAbsorb(f); len(again) != 0 {
			t.Fatalf("second absorb diffs = %q, want none", again)
		}
	})
}

// A section summary follows the same rules as the global one, and an edit in
// one summary leaves the other alone.
func TestManualEditSectionSummary(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		globalRels := editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		rels := editPutCards(f, editSectionCardsPrefix(editSection), "delta", "epsilon")
		secPath := domain.SummaryRelPathOfSection(editSection)
		f.putFile(secPath, []byte("- Uses Go\n- Ships weekly\n"))
		editRefresh(f, domain.GlobalSectionID)
		editRefresh(f, editSection)
		globalBefore := editSummary(f, domain.GlobalSummaryRelPath)
		sum := editSummary(f, secPath)
		if !editLinked(sum, rels[0]) || !editLinked(sum, rels[1]) || editLinked(sum, globalRels[0]) {
			t.Fatalf("section baseline links the wrong cards:\n%s", sum)
		}

		edited := editDropLink(f, sum, rels[0])
		edited = strings.Replace(edited, "- Ships weekly\n", "- Ships daily\n", 1)
		f.putFile(secPath, []byte(edited))
		diffs := editAbsorb(f)
		if len(diffs) != 1 || !strings.Contains(diffs[0], secPath) ||
			!strings.Contains(diffs[0], "- - Ships weekly") || !strings.Contains(diffs[0], "+ - Ships daily") {
			t.Fatalf("section diffs = %q", diffs)
		}
		if !editHidden(f, rels[0]) || editHidden(f, rels[1]) {
			t.Fatal("section link deletion hid the wrong cards")
		}
		if _, ok := f.file(rels[0]); !ok {
			t.Fatal("hiding a section link deleted the card file")
		}
		// A routine refresh leaves an edit no librarian run has seen alone.
		editRefresh(f, editSection)
		if got := editSummary(f, secPath); got != edited {
			t.Fatalf("a routine refresh rewrote an unconsolidated edit:\n%s", got)
		}
		must(t, "refresh after consolidation", f.svc.RefreshSummaries(f.ctx(), f.owner, domain.DefaultScopeID, f.state().ResetEpoch))
		sum = editSummary(f, secPath)
		editNoMarkers(f, sum)
		inline, _ := domain.SplitSummary(sum)
		if inline != "- Uses Go\n- Ships daily" || editLinked(sum, rels[0]) || !editLinked(sum, rels[1]) {
			t.Fatalf("refreshed section summary:\n%s", sum)
		}
		editAssertBaseline(f, secPath)
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != globalBefore {
			t.Fatalf("section edit changed the global summary:\n%s", got)
		}

		// Whole-file delete of the section summary rebuilds it from its cards.
		_, tok, err := f.clouds.Read(f.ctx(), f.owner, secPath)
		must(t, "read section summary", err)
		must(t, "delete section summary", f.clouds.Delete(f.ctx(), f.owner, secPath, tok))
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("section delete produced diffs %q", diffs)
		}
		sum = editSummary(f, secPath)
		if editLinked(sum, rels[0]) || !editLinked(sum, rels[1]) {
			t.Fatalf("regenerated section summary:\n%s", sum)
		}
		editAssertBaseline(f, secPath)
	})
}
