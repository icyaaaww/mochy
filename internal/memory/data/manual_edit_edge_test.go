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
		if !strings.HasPrefix(sum, domain.ActiveCardsHeading+"\n") || !editLinked(sum, rels[0]) {
			t.Fatalf("refreshed empty summary:\n%s", sum)
		}
		editAssertBaseline(f, domain.GlobalSummaryRelPath)
	})
}

// Emptying a summary that had a baseline hands a uniform unified diff without
// deleting card files or removing the summary file.
func TestManualEditEmptiedSummaryKeepsCards(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		rels := editPutCards(f, domain.GlobalCardsPrefix, "alpha", "beta")
		editRefresh(f, domain.GlobalSectionID)
		f.putFile(domain.GlobalSummaryRelPath, []byte{})

		diffs, handed := editAbsorbWithHanded(f)
		if len(diffs) != 1 || len(handed) != 1 || !strings.Contains(diffs[0], rels[0]) {
			t.Fatalf("emptied summary diffs=%q handed=%+v", diffs, handed)
		}
		for _, rel := range rels {
			if _, ok := f.file(rel); !ok {
				t.Fatalf("emptying the summary deleted %s", rel)
			}
			if editHidden(f, rel) {
				t.Fatalf("emptying the summary prematurely hid %s", rel)
			}
		}
		if _, ok := f.file(domain.GlobalSummaryRelPath); !ok {
			t.Fatal("emptying the summary removed the file")
		}
	})
}

// A summary holding only Active Cards: deleting a link hands a unified diff
// (without prematurely hiding the card), and once the librarian hides it and
// succeeds, a fact the user writes above the list is also reported via unified
// diff and preserved until consolidated.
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
		delDiffs, delHanded := editAbsorbWithHanded(f)
		if len(delDiffs) != 1 || !strings.Contains(delDiffs[0], rels[1]) {
			t.Fatalf("link deletion diffs = %q", delDiffs)
		}
		if editHidden(f, rels[1]) || editHidden(f, rels[0]) {
			t.Fatal("absorb must not prematurely hide cards")
		}
		hiddenBeta := editCard("c-beta")
		hiddenBeta.FrontpageHidden = true
		f.putCard(rels[1], hiddenBeta)
		editCompleteHandedPass(f, delHanded)

		sum = editSummary(f, domain.GlobalSummaryRelPath)
		f.putFile(domain.GlobalSummaryRelPath, []byte("- Allergic to peanuts\n\n"+sum))
		diffs, handed := editAbsorbWithHanded(f)
		if len(diffs) != 1 || !strings.Contains(diffs[0], "+- Allergic to peanuts") {
			t.Fatalf("added fact diffs = %q", diffs)
		}
		f.putCard(domain.GlobalCardsPrefix+"allergy.md", domain.Card{
			ID: "c-allergy", Title: "Allergy", Summary: "Allergic to peanuts",
			Origin: domain.OriginExplicit, Pinned: true, UpdatedAt: start, Body: "Allergic to peanuts.",
		})
		editCompleteHandedPass(f, handed)
		sum = editSummary(f, domain.GlobalSummaryRelPath)
		if !strings.Contains(sum, "Allergic to peanuts") {
			t.Fatalf("added fact card not surfaced:\n%s", sum)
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
		diffs, _, err := f.svc.AbsorbManualEdits(f.ctx(), f.owner, domain.DefaultScopeID, stale)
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
		if diffs := editAbsorb(f); len(diffs) != 1 || editHidden(f, rels[0]) {
			t.Fatalf("absorb at the current epoch = %q, hidden %v", diffs, editHidden(f, rels[0]))
		}
	})
}
