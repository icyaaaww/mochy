package data_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// An empty summary file the service has no baseline for is absorbed as it is,
// and a later refresh fills in Active Cards beneath the (empty) inline area.
func TestManualEditEmptySummaryWithoutBaseline(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha")
		f.putFile(domain.GlobalSummaryRelPath, []byte{})

		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("empty summary produced diffs %q", diffs)
		}
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != "" {
			t.Fatalf("empty summary overwritten by absorb:\n%s", got)
		}

		editRefresh(f, domain.GlobalSectionID)
		sum := editSummary(f, domain.GlobalSummaryRelPath)
		if inline, _ := domain.SplitSummary(sum); inline != "" || !editLinked(sum, rels[0]) {
			t.Fatalf("refreshed empty summary:\n%s", sum)
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
	})
}

// Emptying a summary that had a baseline is an edit, not a delete: it reports
// no inline diff when the baseline had no inline facts and never deletes a
// card file.
func TestManualEditEmptiedSummaryKeepsCards(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha", "beta")
		editRefresh(f, domain.GlobalSectionID)
		f.putFile(domain.GlobalSummaryRelPath, []byte{})

		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("emptied summary produced diffs %q", diffs)
		}
		for _, rel := range rels {
			if _, ok := f.file(rel); !ok {
				t.Fatalf("emptying the summary deleted %s", rel)
			}
		}
		if _, ok := f.file(domain.GlobalSummaryRelPath); !ok {
			t.Fatal("emptying the summary removed the file")
		}
	})
}

// A summary holding only Active Cards: deleting a link hides its card with no
// inline diff, and a fact the user then writes above the list is reported
// and kept.
func TestManualEditOnlyActiveCards(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha", "beta")
		editRefresh(f, domain.GlobalSectionID)
		sum := editSummary(f, domain.GlobalSummaryRelPath)
		if !strings.HasPrefix(sum, domain.ActiveCardsHeading+"\n") {
			t.Fatalf("summary without inline facts:\n%s", sum)
		}

		f.putFile(domain.GlobalSummaryRelPath, []byte(editDropLink(f, sum, rels[1])))
		if diffs := editAbsorb(f); len(diffs) != 0 {
			t.Fatalf("link deletion produced diffs %q", diffs)
		}
		if !editHidden(f, rels[1]) || editHidden(f, rels[0]) {
			t.Fatal("link deletion hid the wrong cards")
		}

		sum = editSummary(f, domain.GlobalSummaryRelPath)
		f.putFile(domain.GlobalSummaryRelPath, []byte("- Allergic to peanuts\n\n"+sum))
		diffs := editAbsorb(f)
		if len(diffs) != 1 || !strings.Contains(diffs[0], "+ - Allergic to peanuts") {
			t.Fatalf("added fact diffs = %q", diffs)
		}
		must(t, "refresh after consolidation", f.svc.RefreshSummaries(f.ctx(), f.owner, domain.DefaultScopeID, f.state().ResetEpoch))
		sum = editSummary(f, domain.GlobalSummaryRelPath)
		if inline, _ := domain.SplitSummary(sum); inline != "- Allergic to peanuts" {
			t.Fatalf("added fact not kept:\n%s", sum)
		}
		if !editLinked(sum, rels[0]) || editLinked(sum, rels[1]) {
			t.Fatalf("Active Cards after adding a fact:\n%s", sum)
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
	})
}

// A stale reset_epoch makes absorb and refresh refuse with ErrEpochMismatch
// and write nothing: no file, no hidden flag, no baseline.
func TestManualEditStaleEpochWritesNothing(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha", "beta")
		editRefresh(f, domain.GlobalSectionID)
		sum := editSummary(f, domain.GlobalSummaryRelPath)
		edited := "- New fact\n\n" + editDropLink(f, sum, rels[0])
		f.putFile(domain.GlobalSummaryRelPath, []byte(edited))
		editPutCards(f, domain.GlobalCardsPrefix, "gamma")

		before := f.state()
		writes := len(f.cloud.written)
		stale := before.ResetEpoch + 1
		diffs, err := f.svc.AbsorbManualEdits(f.ctx(), f.owner, domain.DefaultScopeID, stale)
		if !errors.Is(err, domain.ErrEpochMismatch) || len(diffs) != 0 {
			t.Fatalf("stale absorb = %q, %v; want ErrEpochMismatch", diffs, err)
		}
		err = f.svc.RefreshSummary(f.ctx(), f.owner, domain.DefaultScopeID, domain.GlobalSectionID, stale)
		if !errors.Is(err, domain.ErrEpochMismatch) {
			t.Fatalf("stale refresh err = %v, want ErrEpochMismatch", err)
		}

		if n := len(f.cloud.written); n != writes {
			t.Fatalf("stale calls wrote %q", f.cloud.written[writes:])
		}
		if got := editSummary(f, domain.GlobalSummaryRelPath); got != edited {
			t.Fatalf("stale calls changed the summary:\n%s", got)
		}
		if editHidden(f, rels[0]) {
			t.Fatal("stale absorb hid a card")
		}
		after := f.state()
		p := domain.GlobalSummaryRelPath
		if after.LastTokens[p] != before.LastTokens[p] || after.LastGeneratedSummaries[p] != before.LastGeneratedSummaries[p] {
			t.Fatal("stale calls moved the baseline")
		}

		// The pending edit is still absorbed once the right epoch is used.
		if diffs := editAbsorb(f); len(diffs) != 1 || !editHidden(f, rels[0]) {
			t.Fatalf("absorb at the current epoch = %q, hidden %v", diffs, editHidden(f, rels[0]))
		}
	})
}
