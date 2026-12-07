package app

import (
	"context"
	"maps"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// slicePlan is one branch's sandwich input for a librarian pass: the source
// conversation's active system prompt and leading context rules, prior episode,
// a few entries before the cursor as context, and the new entries [from, to]
// that fit the slice budget. head is the branch's head when read.
type slicePlan struct {
	tree                 kernel.TreeID
	branch               kernel.BranchID
	from, to             kernel.Seq
	head                 kernel.Seq
	sourceSystemPrompt   string
	sourceLeadingContext string
	episode              string
	overlap              string
	text                 string
}

type sliceUnit struct {
	seq kernel.Seq
	ev  []domain.Evidence
}

// maxSliceScanEntries bounds physical entries scanned (including control
// entries) for a single maintenance slice plan.
const maxSliceScanEntries = 512

// buildSandwichSlice plans c's next increment in a single Conv.View read
// snapshot, reading the branch page by page only as far as the folded digest
// budget needs. alive is false when the source branch is gone. The plan's to
// is the last entry that fit, so what did not fit stays past the cursor for
// the next pass instead of being skipped.
func (s *Service) buildSandwichSlice(ctx context.Context, o kernel.OwnerID, c domain.Cursor, model string, backlogDepth int) (slicePlan, bool, error) {
	p := slicePlan{branch: c.BranchID, from: c.BranchUpToSeq + 1, to: c.BranchUpToSeq}
	if s.d.Conv == nil {
		return p, false, nil
	}
	// Resolve model window BEFORE entering Conv.View to avoid store.ErrNestedTx.
	window, err := s.modelWindow(ctx, o, model)
	if err != nil {
		return p, false, err
	}
	sourceBlockLimit := domain.SourceContextBlockLimit(window)

	alive := true
	err = s.d.Conv.View(ctx, func(ctx context.Context, r convapp.Reads) error {
		p = slicePlan{branch: c.BranchID, from: c.BranchUpToSeq + 1, to: c.BranchUpToSeq}
		alive = true
		br := r.Branches()

		before, err := br.ReadPhysicalRange(ctx, o, c.BranchID, max(p.from-domain.OverlapEntries, 2), p.from-1)
		if isGone(err) {
			alive = false
			return nil
		}
		if err != nil {
			return err
		}
		p.tree, p.head = before.TreeID, before.Head
		if p.head < p.from {
			return nil
		}

		// Guard GetEpisode against stale summaries left over after ResetScope.
		ep, found, err := br.GetEpisode(ctx, c.BranchID)
		if err != nil {
			return err
		}
		if found && ep.CoveredUpToSeq <= c.BranchUpToSeq {
			p.episode = ep.SummaryText
		}

		last, err := br.ReadPhysicalRange(ctx, o, c.BranchID, p.head, p.head)
		if err != nil {
			return err
		}
		var age time.Duration
		if len(last.Entries) > 0 && !last.Entries[0].At.IsZero() {
			age = s.d.Clock.Now().Sub(last.Entries[0].At)
		}
		baseBudget := domain.CoarsenedSliceBudget(window, backlogDepth, age)

		// Page the increment starting at max(p.from, 2), counting every
		// physical entry (including control entries) toward maxSliceScanEntries
		// so long control runs never scan unboundedly.
		var (
			incEntries []convdomain.PhysicalEntry
			freshCount int
			digestUsed int
			scannedTo  = c.BranchUpToSeq
		)
		scanFrom := max(p.from, 2)
		for scanFrom <= p.head {
			scanEnd := min(scanFrom+pageEntries-1, p.head)
			sl, err := br.ReadPhysicalRange(ctx, o, c.BranchID, scanFrom, scanEnd)
			if err != nil {
				return err
			}
			if len(sl.Entries) == 0 {
				break
			}
			for _, e := range sl.Entries {
				incEntries = append(incEntries, e)
				scannedTo = e.Ref.Seq
				if isSubstantiveNode(e.Entry) {
					if ev := stampEvidence(domain.MessageEvidence(e.Entry.(wire.Node)), e); len(ev) > 0 {
						digestUsed += domain.EstimateEvidenceDigestTokens(ev, nil)
						freshCount++
					}
				}
				if len(incEntries) >= maxSliceScanEntries {
					break
				}
			}
			if len(incEntries) >= maxSliceScanEntries || (freshCount > 0 && digestUsed > baseBudget) || sl.ToSeq >= sl.Head {
				break
			}
			scanFrom = sl.ToSeq + 1
		}
		if freshCount == 0 {
			// Only genesis/control/superseded entries exist up to scannedTo:
			// settle p.head when the scan reached the head (including genesis-only
			// branches at seq 1), or scannedTo if maxSliceScanEntries stopped early.
			if len(incEntries) >= maxSliceScanEntries && scannedTo < p.head {
				p.to = scannedTo
			} else {
				p.to = p.head
			}
			return nil
		}

		// Anchor baseline before the earliest displayed overlap or increment entry.
		windowStart := max(p.from, 2)
		for _, e := range before.Entries {
			if isDisplayedEntry(e.Entry) {
				windowStart = e.Ref.Seq
				break
			}
		}

		baseline, err := resolveSourceContext(ctx, br, o, c.BranchID, windowStart-1)
		if err != nil {
			return err
		}
		hoistTurn1Epoch(&baseline, before.Entries, incEntries)

		p.sourceSystemPrompt, p.sourceLeadingContext = domain.FormatSourceContext(baseline, window)
		sliceBudget := domain.DeductHeaderBudget(window, baseBudget, p.sourceSystemPrompt, p.sourceLeadingContext)

		// Build overlap evidence (interleaving transitions + messages) and
		// extract unanswered AskUserQuestion calls so cross-boundary replies
		// arriving in the increment stay promoted to humanTier.
		curInstr := baseline.Instructions
		var overlapEv []domain.Evidence
		for _, e := range before.Entries {
			overlapEv = append(overlapEv, entryEvidence(e, baseline.HoistedRef, &curInstr, sourceBlockLimit)...)
		}
		priorQuestions := domain.PendingQuestions(overlapEv)

		// Single pass over incEntries: group each substantive message with its
		// immediately preceding transitions into one unit, and track any
		// trailing post-last-message transitions separately.
		var (
			units    []sliceUnit
			pending  []domain.Evidence
			trailing []sliceUnit
		)
		for _, e := range incEntries {
			ev := entryEvidence(e, baseline.HoistedRef, &curInstr, sourceBlockLimit)
			if len(ev) == 0 {
				continue
			}
			if isSubstantiveNode(e.Entry) {
				units = append(units, sliceUnit{seq: e.Ref.Seq, ev: append(pending, ev...)})
				pending = nil
				trailing = nil
			} else {
				pending = append(pending, ev...)
				trailing = append(trailing, sliceUnit{seq: e.Ref.Seq, ev: ev})
			}
		}

		digestSizes := make([]int, len(units))
		runningQ := maps.Clone(priorQuestions)
		if runningQ == nil {
			runningQ = map[string]string{}
		}
		for i, u := range units {
			digestSizes[i] = domain.EstimateEvidenceDigestTokens(u.ev, runningQ)
			domain.MergePendingQuestions(runningQ, u.ev)
		}
		take := domain.FitSlice(digestSizes, sliceBudget)

		var (
			takenEv  []domain.Evidence
			takenTok int
		)
		for i := range take {
			takenEv = append(takenEv, units[i].ev...)
			takenTok += digestSizes[i]
		}
		p.to = units[take-1].seq
		if take == len(units) && scannedTo == p.head {
			// Include trailing post-last-message transitions only while they fit
			// within remaining sliceBudget; leave overflowing trailing
			// transitions past p.to for the next slice so taken messages are
			// never evicted.
			allTrailingFit := true
			for _, tr := range trailing {
				tok := domain.EstimateEvidenceTokens(tr.ev)
				if takenTok+tok > sliceBudget {
					allTrailingFit = false
					break
				}
				takenEv = append(takenEv, tr.ev...)
				takenTok += tok
				p.to = tr.seq
			}
			if allTrailingFit {
				p.to = p.head
			}
		}

		p.overlap = domain.SerializeEvidence(overlapEv, domain.OverlapTokens)
		p.text = domain.SerializeEvidenceDigest(takenEv, sliceBudget, priorQuestions)
		return nil
	})
	if err != nil {
		return p, false, err
	}
	return p, alive, nil
}
