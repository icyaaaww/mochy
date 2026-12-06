package app

import (
	"context"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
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

// buildSandwichSlice plans c's next increment in a single Conv.View read
// snapshot, reading the branch page by page only as far as the budget needs.
// alive is false when the source branch is gone. The plan's to is the last
// entry that fit, so what did not fit stays past the cursor for the next pass
// instead of being skipped.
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

		// Page the increment starting at max(p.from, 2), keeping track of
		// substantive messages so control-only prefixes never stop pagination
		// early or trigger empty librarian runs.
		var (
			incEntries []convdomain.PhysicalEntry
			freshCount int
			used       int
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
				if !isSubstantiveNode(e.Entry) {
					continue
				}
				n := e.Entry.(wire.Node)
				ev := domain.MessageEvidence(n)
				if len(ev) == 0 {
					continue
				}
				used += domain.EstimateEvidenceTokens(ev)
				freshCount++
			}
			if (freshCount > 0 && used > baseBudget) || sl.ToSeq >= sl.Head {
				break
			}
			scanFrom = sl.ToSeq + 1
		}
		if freshCount == 0 {
			// Only genesis/control/superseded entries exist up to p.head: settle
			// without opening HistoryCursor or launching a librarian run.
			p.to = p.head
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

		sizes := make([]int, len(units))
		for i, u := range units {
			sizes[i] = domain.EstimateEvidenceTokens(u.ev)
		}
		take := domain.FitSlice(sizes, sliceBudget)

		var (
			takenEv  []domain.Evidence
			takenTok int
		)
		for i := range take {
			takenEv = append(takenEv, units[i].ev...)
			takenTok += sizes[i]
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
		p.text = domain.SerializeEvidenceWithQuestions(takenEv, sliceBudget, priorQuestions)
		return nil
	})
	if err != nil {
		return p, false, err
	}
	return p, alive, nil
}

// ReadAuthorizedSlice serves the librarian-only memory_read_slice tool: inside
// one consistent read snapshot (store.DB.Read when ReadBind is wired) it
// verifies the calling run holds the owner's maintenance slot, clamps the
// requested range to the slot's source branch and target sequence, resolves
// the governing SourceContext baseline at from-1, and returns redacted
// reference headers plus interleaved chronological evidence.
func (s *Service) ReadAuthorizedSlice(ctx context.Context, owner kernel.OwnerID, run kernel.RunID, branch kernel.BranchID, from, to kernel.Seq) (string, error) {
	if run == "" || s.d.DB == nil || s.d.Conv == nil {
		return "", ErrUnauthorizedSlice
	}
	window, err := s.sliceModelWindow(ctx, owner, branch)
	if err != nil {
		return "", err
	}
	sourceBlockLimit := domain.SourceContextBlockLimit(window)

	var out string
	readBody := func(ctx context.Context, v2 V2Repo, br convapp.BranchRepo) error {
		out = ""
		st, _, err := v2.GetState(owner, domain.DefaultScopeID)
		if err != nil {
			return err
		}
		if st.ActiveRunID != run || st.Active.Branch == "" || st.Active.Branch != branch {
			return ErrUnauthorizedSlice
		}
		clampedTo := to
		if clampedTo <= 0 || clampedTo > st.Active.ToSeq {
			clampedTo = st.Active.ToSeq
		}
		sl, err := br.ReadPhysicalRange(ctx, owner, branch, from, clampedTo)
		if err != nil {
			return err
		}
		if len(sl.Entries) == 0 {
			return nil
		}

		windowStart := max(from, 2)
		if sl.Entries[0].Ref.Seq >= 2 {
			windowStart = sl.Entries[0].Ref.Seq
		}
		baseline, err := resolveSourceContext(ctx, br, owner, branch, windowStart-1)
		if err != nil {
			return err
		}
		hoistTurn1Epoch(&baseline, sl.Entries)
		// When rereading a prefix such as [2, 2] before the Turn-1 initial
		// ContextEpoch at seq=3, peek ahead up to Active.ToSeq (stopping at
		// the first model/tool turn) so the Turn-1 baseline is still resolved.
		if !baseline.HasEpoch && !baseline.HasPriorModelTurn && !hasModelTurn(sl.Entries) && clampedTo < st.Active.ToSeq {
			for peekFrom := clampedTo + 1; peekFrom <= st.Active.ToSeq; {
				peekEnd := min(peekFrom+pageEntries-1, st.Active.ToSeq)
				peek, err := br.ReadPhysicalRange(ctx, owner, branch, peekFrom, peekEnd)
				if err != nil {
					return err
				}
				if len(peek.Entries) == 0 {
					break
				}
				hoistTurn1Epoch(&baseline, peek.Entries)
				if baseline.HasEpoch || hasModelTurn(peek.Entries) || peek.ToSeq >= st.Active.ToSeq {
					break
				}
				peekFrom = peek.ToSeq + 1
			}
		}

		curInstr := baseline.Instructions
		var evs []domain.Evidence
		for _, e := range sl.Entries {
			evs = append(evs, entryEvidence(e, baseline.HoistedRef, &curInstr, sourceBlockLimit)...)
		}

		sysPrompt, leading := domain.FormatSourceContext(baseline, window)
		header := domain.FormatSourceContextHeader(sysPrompt, leading)
		bodyBudget := domain.DeductHeaderBudget(window, max(domain.NormalSliceTokens, sourceBlockLimit), sysPrompt, leading)
		body := domain.SerializeEvidence(evs, bodyBudget)
		out = header + body
		return nil
	}

	if s.d.ReadBind != nil {
		err = s.d.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
			return readBody(ctx, s.d.ReadBind(sn), s.d.Conv.ReadBind(sn).Branches())
		})
	} else {
		err = s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			return readBody(ctx, s.d.Bind(tx).V2, s.d.Conv.Bind(tx, nil).Branches())
		})
	}
	if err != nil {
		return "", err
	}
	return out, nil
}

// sliceModelWindow resolves the context window for ReadAuthorizedSlice before
// opening the slice read snapshot so catalog lookups never nest transactions.
func (s *Service) sliceModelWindow(ctx context.Context, owner kernel.OwnerID, branch kernel.BranchID) (int, error) {
	if s.d.Models == nil {
		return 0, nil
	}
	var chosen, lastRun, lastTool string
	if err := s.tx.do(ctx, func(r Repos) error {
		chosen, lastRun, lastTool = "", "", ""
		cfg, _, err := r.Settings.Get(ctx, owner)
		if err != nil {
			return err
		}
		chosen = cfg.Model()
		st, _, err := r.V2.GetState(owner, domain.DefaultScopeID)
		if err != nil {
			return err
		}
		lastTool = st.LastToolModel
		c, found, err := r.V2.GetCursor(owner, domain.DefaultScopeID, branch)
		if err != nil {
			return err
		}
		if found {
			lastRun = c.LastRunModel
		}
		return nil
	}); err != nil {
		return 0, err
	}
	for _, cand := range []string{chosen, s.cfg.DefaultMemoryModel(), lastRun, lastTool} {
		if cand == "" {
			continue
		}
		w, err := s.modelWindow(ctx, owner, cand)
		if err != nil {
			return 0, err
		}
		if w > 0 {
			return w, nil
		}
	}
	return 0, nil
}
