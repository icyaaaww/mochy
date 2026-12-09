package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

const (
	defaultActiveCardCap = 24
	maxInspectRetries    = 3
)

var errHealedReanchor = errors.New("memory: healed pending summary requires re-anchor")

type summaryObservation struct {
	exists            bool
	curText           string
	curTok            string
	baseText          string
	baseTok           string
	adopted           bool
	adoptedRef        string
	retiredRefs       []string
	diff              string
	healedPending     bool
	inFlightMultiPage bool
}

// loadSectionCardEntries reads and parses all valid cards belonging to section
// (domain.GlobalSectionID or "<section-name>").
func (s *Service) loadSectionCardEntries(ctx context.Context, o kernel.OwnerID, section string) ([]domain.CardEntry, error) {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return nil, err
	}
	return s.readCardEntries(ctx, o, listed, section)
}

func (s *Service) readCardEntries(ctx context.Context, o kernel.OwnerID, listed map[string]domain.ListedFile, section string) ([]domain.CardEntry, error) {
	var paths []string
	for p := range listed {
		if domain.IsCardRelPath(p) && domain.SectionOfRelPath(p) == section {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	out := make([]domain.CardEntry, 0, len(paths))
	for _, p := range paths {
		raw, _, rerr := s.d.Cloud.Read(ctx, o, p)
		if errors.Is(rerr, fs.ErrNotExist) {
			continue
		}
		if rerr != nil {
			return nil, rerr
		}
		card, perr := domain.ParseCard(raw)
		if perr != nil {
			s.d.Log.WarnContext(ctx, "memory: skip invalid card", "owner", o, "path", p, "err", perr)
			continue
		}
		out = append(out, domain.CardEntry{RelPath: p, Card: card})
	}
	return out, nil
}

// loadAllSectionCards reads every valid card across all sections in one
// listing pass, returning cards grouped independently per section so
// supersedes is computed strictly per section.
func (s *Service) loadAllSectionCards(ctx context.Context, o kernel.OwnerID, listed map[string]domain.ListedFile) (map[string][]domain.CardEntry, error) {
	sections := map[string]bool{}
	for p := range listed {
		if !domain.IsCardRelPath(p) {
			continue
		}
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}
	out := make(map[string][]domain.CardEntry, len(sections))
	for _, sec := range slices.Sorted(maps.Keys(sections)) {
		entries, err := s.readCardEntries(ctx, o, listed, sec)
		if err != nil {
			return nil, err
		}
		out[sec] = entries
	}
	return out, nil
}

// inspectSummary is the single pure observation helper used by both
// AbsorbManualEdits and refreshSummary. It pins LastTokens[sumPath] before
// reading the file, then acquires LockScope and verifies LastTokens[sumPath]
// did not move while reading (retrying up to maxInspectRetries times).
//
// Pending desktop publishes (pending_publish_json[sumPath]) are reconciled
// atomically inside the same LockScope transaction:
//   - Stale ResetEpoch (!= expectedEpoch): cleared and ignored.
//   - On-disk curTok == TargetToken: committed as baseline and cleared
//     (post-rename crash recovery).
//   - On-disk matches FileExpected (in-flight write): NEVER cleared here.
//   - On-disk differs from both FileExpected and TargetToken (external
//     overwrite): cleared and surfaced as a manual diff.
func (s *Service) inspectSummary(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64) (summaryObservation, error) {
	sumPath := domain.SummaryRelPathOfSection(section)
	for range maxInspectRetries {
		var baseTokBefore string
		if err := s.tx.do(ctx, func(r Repos) error {
			baseTokBefore = ""
			st, _, err := r.V2.GetState(o, scopeID)
			if err != nil {
				return err
			}
			if st.ResetEpoch != expectedEpoch {
				return domain.ErrEpochMismatch
			}
			baseTokBefore = st.LastTokens[sumPath]
			return nil
		}); err != nil {
			return summaryObservation{}, err
		}

		curBytes, curTok, rerr := s.d.Cloud.Read(ctx, o, sumPath)
		exists := rerr == nil
		if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return summaryObservation{}, rerr
		}
		curText := string(curBytes)

		var (
			lastTok           string
			lastText          string
			adopted           bool
			adoptedRef        string
			retiredRefs       []string
			inFlightMultiPage bool
			stale             bool
			healed            bool
			healedText        string
		)
		if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			lastTok, lastText, adopted, adoptedRef, retiredRefs, inFlightMultiPage, stale, healed, healedText = "", "", false, "", nil, false, false, false, ""
			r := s.d.Bind(tx)
			if err := r.V2.LockScope(o, scopeID); err != nil {
				return err
			}
			st, _, err := r.V2.GetState(o, scopeID)
			if err != nil {
				return err
			}
			if st.ResetEpoch != expectedEpoch {
				return domain.ErrEpochMismatch
			}
			lastTok = st.LastTokens[sumPath]
			if lastTok != baseTokBefore {
				stale = true
				return nil
			}
			lastText = st.LastGeneratedSummaries[sumPath]
			h := st.HandedEdits[sumPath]
			inFlightMultiPage = !h.Adopted && h.DeliveredBytes < h.TotalBytes && (h.DeliveredBytes > 0 || h.HasRevertBase)
			retiredRefs = slices.Clone(h.RetiredRefs)
			adopted = lastTok != "" && h.EffectiveAdoptedToken() == lastTok
			if adopted {
				adoptedRef = h.EffectiveAdoptedRef()
			}

			if pending, hasPending := st.PendingPublish[sumPath]; hasPending {
				if pending.ResetEpoch != expectedEpoch {
					if busy, err := s.resetBusy(ctx, tx, o); err != nil {
						return err
					} else if busy {
						return ErrBusy
					}
					nextPending := maps.Clone(st.PendingPublish)
					delete(nextPending, sumPath)
					return r.V2.SavePendingPublish(o, scopeID, expectedEpoch, nextPending)
				}
				switch {
				case exists && curTok == pending.TargetToken:
					if busy, err := s.resetBusy(ctx, tx, o); err != nil {
						return err
					} else if busy {
						return ErrBusy
					}
					if err := commitSingleBaselineIn(r.V2, o, scopeID, st, sumPath, pending.TargetToken, pending.TargetText); err != nil {
						return err
					}
					healed = true
					healedText = pending.TargetText
					return nil
				case (!exists && pending.FileExpected == "") || (exists && curTok == pending.FileExpected):
					// In-flight publish managed by single-writer Refresh: never clear it here.
				default:
					if busy, err := s.resetBusy(ctx, tx, o); err != nil {
						return err
					} else if busy {
						return ErrBusy
					}
					nextPending := maps.Clone(st.PendingPublish)
					delete(nextPending, sumPath)
					return r.V2.SavePendingPublish(o, scopeID, expectedEpoch, nextPending)
				}
			}
			return nil
		}); err != nil {
			return summaryObservation{}, err
		}
		if stale {
			continue
		}
		if healed {
			return summaryObservation{
				exists:        true,
				curText:       curText,
				curTok:        curTok,
				baseText:      healedText,
				baseTok:       curTok,
				healedPending: true,
			}, nil
		}

		base := domain.CardOnlySummary(lastText)
		obs := summaryObservation{
			exists:            exists,
			curText:           curText,
			curTok:            curTok,
			baseText:          base,
			baseTok:           lastTok,
			adopted:           adopted,
			adoptedRef:        adoptedRef,
			retiredRefs:       retiredRefs,
			inFlightMultiPage: inFlightMultiPage,
		}
		if !exists {
			return obs, nil
		}
		if curTok != "" && curTok == lastTok && (adopted || domain.CanonicalText(lastText) == domain.CanonicalText(base)) {
			return obs, nil
		}
		diffBase := base
		if adopted {
			if adoptedRef != "" {
				refBytes, _, rerr := s.d.Cloud.Read(ctx, o, adoptedRef)
				if errors.Is(rerr, fs.ErrNotExist) {
					s.d.Log.ErrorContext(ctx, "memory: adopted manual-edit snapshot missing; clearing ref to re-deliver current summary", "owner", o, "path", sumPath, "ref", adoptedRef)
					if herr := s.clearMissingAdoptedRef(ctx, o, scopeID, sumPath, lastTok, expectedEpoch); herr != nil {
						if errors.Is(herr, ErrConflict) {
							continue
						}
						return summaryObservation{}, herr
					}
					obs.adopted = false
					obs.adoptedRef = ""
					obs.baseText = ""
					diffBase = ""
				} else if rerr != nil {
					return summaryObservation{}, fmt.Errorf("read adopted manual-edit snapshot %q: %w", adoptedRef, rerr)
				} else {
					diffBase = string(refBytes)
					obs.baseText = diffBase
				}
			} else {
				diffBase = lastText
				obs.baseText = diffBase
			}
		}
		obs.diff = domain.UnifiedDiff(sumPath, diffBase, curText)
		if obs.diff != "" {
			// Legacy/fallback crash-after-rename recovery: if the on-disk file
			// already equals the deterministic card-only render, self-heal the
			// baseline so neither Maintain nor Refresh misreports a system write
			// as an owner edit.
			rendered, rerr := s.renderSectionSummary(ctx, o, scopeID, section, expectedEpoch)
			if rerr == nil && domain.CanonicalText(curText) == domain.CanonicalText(rendered) {
				if err := s.selfHealBaseline(ctx, o, scopeID, sumPath, lastTok, curTok, rendered, expectedEpoch); err != nil {
					if errors.Is(err, ErrConflict) {
						continue
					}
					return summaryObservation{}, err
				}
				obs.baseTok = curTok
				obs.baseText = rendered
				obs.diff = ""
				obs.healedPending = true
			}
		}
		return obs, nil
	}
	return summaryObservation{}, ErrConflict
}

func (s *Service) loadStatsMap(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) (map[string]domain.CardStats, error) {
	var statsList []domain.CardStats
	if err := s.tx.do(ctx, func(r Repos) error {
		statsList = nil
		st, _, err := r.V2.GetState(o, scopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch != expectedEpoch {
			return domain.ErrEpochMismatch
		}
		statsList, err = r.V2.ListCardStats(o, scopeID)
		return err
	}); err != nil {
		return nil, err
	}
	statsMap := make(map[string]domain.CardStats, len(statsList))
	for _, cs := range statsList {
		statsMap[cs.RelPath] = cs
	}
	return statsMap, nil
}

func (s *Service) renderSectionSummary(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64) (string, error) {
	entries, err := s.loadSectionCardEntries(ctx, o, section)
	if err != nil {
		return "", err
	}
	statsMap, err := s.loadStatsMap(ctx, o, scopeID, expectedEpoch)
	if err != nil {
		return "", err
	}
	joinedStats := normalizeStatsForCards(statsMap, entries, s.d.Cloud.LocalRoot() != "")
	active := domain.SelectActiveCards(entries, joinedStats, s.d.Clock.Now(), defaultActiveCardCap)
	return domain.RenderSummary(active, domain.SummaryMaxTokens, domain.SummaryMaxLines), nil
}

// AbsorbManualEdits inspects global/summary.md and all sections/*/summary.md
// via inspectSummary. Every owner deviation is delivered losslessly as a
// unified diff: edits fitting within MaxManualDiffPageBytes (24,000 B) complete
// in a single pass, while larger edits (including single lines > 24,000 B)
// paginate cleanly across multiple runs via UTF-8 rune-aligned slices tracked
// in HandedEdit.DeliveredBytes / PendingDeliveredBytes. Summaries exceeding
// MaxInlineObservedSummaryBytes (256 KiB) store their observed baseline in an
// immutable content-addressed snapshot (ObservedRef) instead of bloating DB
// rows. Mid-delivery re-edits recompute from byte 0 with an explicit
// idempotent-absorption note.
func (s *Service) AbsorbManualEdits(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) ([]string, map[string]domain.HandedEdit, error) {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	return s.absorbManualEditsWithListed(ctx, o, scopeID, expectedEpoch, listed)
}

func (s *Service) absorbManualEditsWithListed(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64, listed map[string]domain.ListedFile) ([]string, map[string]domain.HandedEdit, error) {
	var st domain.MemoryState
	if err := s.tx.do(ctx, func(r Repos) error {
		st = domain.MemoryState{}
		var err error
		st, _, err = r.V2.GetState(o, scopeID)
		return err
	}); err != nil {
		return nil, nil, err
	}
	if st.ResetEpoch != expectedEpoch {
		return nil, nil, domain.ErrEpochMismatch
	}
	sections := map[string]bool{domain.GlobalSectionID: true}
	hasCards := map[string]bool{}
	for p := range listed {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
			if domain.IsCardRelPath(p) {
				hasCards[sec] = true
			}
		}
	}
	for p := range st.LastGeneratedSummaries {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}

	var (
		explicitDiffs  []string
		handed         map[string]domain.HandedEdit
		usedBytes      int
		missingSummary bool
	)
	for _, sec := range slices.Sorted(maps.Keys(sections)) {
		sumPath := domain.SummaryRelPathOfSection(sec)
		obs, err := s.inspectSummary(ctx, o, scopeID, sec, expectedEpoch)
		if err != nil {
			return nil, nil, err
		}
		if !obs.exists {
			if hasCards[sec] {
				missingSummary = true
			}
			continue
		}
		prev := st.HandedEdits[sumPath]
		inFlightPrev := !prev.Adopted && prev.DeliveredBytes > 0 && prev.DeliveredBytes < prev.TotalBytes
		hasRevertPrev := !prev.Adopted && prev.DeliveredBytes < prev.TotalBytes && prev.HasRevertBase
		resumingRevert := hasRevertPrev && prev.ObservedToken == obs.curTok
		reEditedAfterFailedRevert := !inFlightPrev && hasRevertPrev && prev.ObservedToken != obs.curTok
		midPageRevert := obs.diff == "" && ((inFlightPrev && prev.ObservedToken != obs.curTok) || reEditedAfterFailedRevert)
		reEdited := !midPageRevert && !resumingRevert &&
			((inFlightPrev && prev.ObservedToken != "" && prev.ObservedToken != obs.curTok) || reEditedAfterFailedRevert)

		var (
			diffText       string
			hasRevertBase  bool
			revertFromText string
			revertFromRef  string
		)
		switch {
		case midPageRevert || reEdited || resumingRevert:
			hasRevertBase = true
			if (midPageRevert || reEdited) && !reEditedAfterFailedRevert {
				revertFromText, revertFromRef = prev.ObservedText, prev.ObservedRef
			} else {
				revertFromText, revertFromRef = prev.RevertFromText, prev.RevertFromRef
			}
			prevBody := revertFromText
			if revertFromRef != "" {
				rawPrev, _, rerr := s.d.Cloud.Read(ctx, o, revertFromRef)
				if errors.Is(rerr, fs.ErrNotExist) {
					s.d.Log.ErrorContext(ctx, "memory: in-flight manual-edit snapshot missing on revert; continuing from empty draft", "owner", o, "path", sumPath, "ref", revertFromRef)
					prevBody = ""
				} else if rerr != nil {
					return nil, nil, fmt.Errorf("read in-flight manual-edit snapshot %q: %w", revertFromRef, rerr)
				} else {
					prevBody = string(rawPrev)
				}
			}
			diffText = buildReEditDiff(sumPath, obs.diff, prevBody, obs.curText)
		case obs.diff == "":
			continue
		default:
			diffText = obs.diff
		}

		totalBytes := len(diffText)
		resuming := (inFlightPrev || hasRevertPrev) &&
			prev.BaseToken == obs.baseTok &&
			prev.ObservedToken == obs.curTok &&
			prev.TotalBytes == totalBytes &&
			!midPageRevert &&
			!reEdited
		startOffset := 0
		if resuming {
			startOffset = prev.DeliveredBytes
		}

		remBytes := domain.MaxManualDiffPageBytes - usedBytes
		if len(explicitDiffs) > 0 && totalBytes-startOffset > remBytes {
			// Leave this section out of handed; Refresh detects the unhanded
			// manual edit and schedules KindMaintain immediately after this run.
			continue
		}
		reusableRef := ""
		if resuming && prev.ObservedRef != "" {
			reusableRef = prev.ObservedRef
		}
		obsText, obsRef, obsPrefix, err := s.prepareObservedSummary(ctx, o, scopeID, sec, obs.curText, reusableRef, expectedEpoch)
		if err != nil {
			return nil, nil, err
		}
		if handed == nil {
			handed = map[string]domain.HandedEdit{}
		}
		chunk, nextOffset := domain.SliceUTF8Page(diffText, startOffset, remBytes)
		usedBytes += len(chunk)
		revertedNote := midPageRevert || (resumingRevert && startOffset == 0 && obs.diff == "")
		reEditedNote := reEdited || (resumingRevert && startOffset == 0 && obs.diff != "")
		explicitDiffs = append(explicitDiffs, formatManualDiffPage(sumPath, diffText, chunk, startOffset, nextOffset, totalBytes, reEditedNote, revertedNote))

		h := domain.HandedEdit{
			BaseToken:      obs.baseTok,
			ObservedToken:  obs.curTok,
			ObservedText:   obsText,
			ObservedRef:    obsRef,
			ObservedPrefix: obsPrefix,
			TotalBytes:     totalBytes,
			HasRevertBase:  hasRevertBase,
			RevertFromText: revertFromText,
			RevertFromRef:  revertFromRef,
		}
		if startOffset == 0 && nextOffset == totalBytes {
			h.DeliveredBytes = totalBytes
		} else {
			h.DeliveredBytes = startOffset
			h.PendingDeliveredBytes = nextOffset
		}
		handed[sumPath] = h
	}
	if missingSummary && s.d.Work != nil {
		now := s.d.Clock.Now()
		if err := s.inEpoch(ctx, o, scopeID, expectedEpoch, func(ctx context.Context, tx store.Tx, _ Repos) error {
			return s.scheduleRefreshTx(ctx, tx, o, scopeID, expectedEpoch, now)
		}); err != nil {
			return nil, nil, err
		}
	}
	return explicitDiffs, handed, nil
}

func buildReEditDiff(sumPath, fromBase, prevDraft, curText string) string {
	deltaFromDraft := domain.UnifiedDiff(sumPath, prevDraft, curText)
	if fromBase == "" {
		if deltaFromDraft != "" {
			return deltaFromDraft
		}
		return fmt.Sprintf("[User reverted %s back to its prior baseline; undo any partial card changes applied during earlier pages.]\n", sumPath)
	}
	if deltaFromDraft == "" {
		return fromBase
	}
	return "[Target diff from baseline (apply idempotently):]\n" + fromBase +
		"\n[Delta from interrupted previous draft (undo any removed items already applied in earlier pages):]\n" + deltaFromDraft
}

func nearestHunkHeader(prefix string) string {
	lines := strings.Split(prefix, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "@@ ") {
			return lines[i]
		}
	}
	return ""
}

func formatManualDiffPage(sumPath, diffText, chunk string, startOffset, nextOffset, totalBytes int, reEdited, reverted bool) string {
	var b strings.Builder
	switch {
	case reverted:
		fmt.Fprintf(&b, "[Note: %s was reverted to its prior baseline before the previous multi-page diff finished; apply this reverse diff from byte 0 to reconcile any partial card changes from earlier pages.]\n", sumPath)
	case reEdited:
		fmt.Fprintf(&b, "[Note: %s was edited again before the previous multi-page diff finished; apply this fresh diff from byte 0 idempotently.]\n", sumPath)
	}
	switch {
	case nextOffset < totalBytes:
		fmt.Fprintf(&b, "[%s diff bytes %d..%d of %d — remaining bytes follow in the next maintenance pass]\n", sumPath, startOffset, nextOffset, totalBytes)
	case startOffset > 0:
		fmt.Fprintf(&b, "[%s diff bytes %d..%d of %d — final page]\n", sumPath, startOffset, nextOffset, totalBytes)
	}
	if startOffset > 0 && startOffset <= len(diffText) {
		lineStart := strings.LastIndexByte(diffText[:startOffset], '\n') + 1
		if startOffset > lineStart {
			linePrefix := diffText[lineStart]
			if hunk := nearestHunkHeader(diffText[:lineStart]); hunk != "" {
				fmt.Fprintf(&b, "[continued %q line under %s]\n%c", string(linePrefix), hunk, linePrefix)
			} else {
				fmt.Fprintf(&b, "[continued %q line]\n%c", string(linePrefix), linePrefix)
			}
		} else if !strings.HasPrefix(chunk, "@@ ") && !strings.HasPrefix(chunk, "--- ") {
			if hunk := nearestHunkHeader(diffText[:startOffset]); hunk != "" {
				fmt.Fprintf(&b, "%s (continued)\n", hunk)
			}
		}
	}
	b.WriteString(chunk)
	return b.String()
}

// refreshSummaries anchors per-path baselines under LockScope (verifying
// reset_epoch and !resetBusy), reads all cards once outside the lock, computes
// supersedes strictly per section, and verifies & publishes each section summary.
func (s *Service) refreshSummaries(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) (bool, error) {
	var (
		anchoredTokens  map[string]string
		statsBeforeList map[string]domain.CardStats
	)
	if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, st domain.MemoryState) error {
		anchoredTokens = maps.Clone(st.LastTokens)
		rows, err := r.V2.ListCardStats(o, scopeID)
		if err != nil {
			return err
		}
		statsBeforeList = make(map[string]domain.CardStats, len(rows))
		for _, row := range rows {
			statsBeforeList[row.RelPath] = row
		}
		return nil
	}); err != nil {
		return false, err
	}
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return false, err
	}
	cardsBySection, err := s.loadAllSectionCards(ctx, o, listed)
	if err != nil {
		return false, err
	}
	statsMap, err := s.syncAndLoadCardStats(ctx, o, scopeID, "", listed, statsBeforeList, expectedEpoch)
	if err != nil {
		return false, err
	}
	sections := map[string]bool{domain.GlobalSectionID: true}
	for p := range listed {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}
	for p := range anchoredTokens {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}
	skippedAny := false
	for _, sec := range slices.Sorted(maps.Keys(sections)) {
		sumPath := domain.SummaryRelPathOfSection(sec)
		skipped, err := s.refreshSectionWithCards(ctx, o, scopeID, sec, cardsBySection[sec], statsMap, anchoredTokens[sumPath], expectedEpoch)
		if errors.Is(err, errHealedReanchor) {
			// inspectSummary healed a crash-pending publish; re-anchor and
			// re-read fresh cards for this section so stale cards never
			// overwrite the healed summary.
			skipped, err = s.refreshSectionOnce(ctx, o, scopeID, sec, expectedEpoch)
			if errors.Is(err, errHealedReanchor) {
				err = ErrConflict
			}
		}
		if err != nil {
			return false, err
		}
		if skipped {
			skippedAny = true
		}
	}
	return skippedAny, nil
}

// RefreshSummary refreshes section's summary without overwriting any unhanded
// owner edit.
func (s *Service) RefreshSummary(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64) error {
	_, err := s.refreshSectionOnce(ctx, o, scopeID, section, expectedEpoch)
	if errors.Is(err, errHealedReanchor) {
		_, err = s.refreshSectionOnce(ctx, o, scopeID, section, expectedEpoch)
		if errors.Is(err, errHealedReanchor) {
			return ErrConflict
		}
	}
	return err
}

func (s *Service) refreshSectionOnce(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64) (bool, error) {
	var (
		anchoredBase    string
		statsBeforeList map[string]domain.CardStats
	)
	sumPath := domain.SummaryRelPathOfSection(section)
	if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, st domain.MemoryState) error {
		anchoredBase = st.LastTokens[sumPath]
		rows, err := r.V2.ListCardStats(o, scopeID)
		if err != nil {
			return err
		}
		statsBeforeList = make(map[string]domain.CardStats, len(rows))
		for _, row := range rows {
			statsBeforeList[row.RelPath] = row
		}
		return nil
	}); err != nil {
		return false, err
	}
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return false, err
	}
	entries, err := s.readCardEntries(ctx, o, listed, section)
	if err != nil {
		return false, err
	}
	statsMap, err := s.syncAndLoadCardStats(ctx, o, scopeID, section, listed, statsBeforeList, expectedEpoch)
	if err != nil {
		return false, err
	}
	return s.refreshSectionWithCards(ctx, o, scopeID, section, entries, statsMap, anchoredBase, expectedEpoch)
}

func (s *Service) refreshSectionWithCards(ctx context.Context, o kernel.OwnerID, scopeID, section string, cards []domain.CardEntry, statsMap map[string]domain.CardStats, anchoredBase string, expectedEpoch int64) (bool, error) {
	sumPath := domain.SummaryRelPathOfSection(section)
	obs, err := s.inspectSummary(ctx, o, scopeID, section, expectedEpoch)
	if err != nil {
		return false, err
	}
	if obs.healedPending {
		return false, errHealedReanchor
	}
	if obs.baseTok != anchoredBase {
		return false, ErrConflict
	}
	if obs.diff != "" || obs.inFlightMultiPage {
		return true, nil
	}
	toRetire := append([]string(nil), obs.retiredRefs...)
	if obs.adoptedRef != "" {
		toRetire = append(toRetire, obs.adoptedRef)
	}
	joinedStats := normalizeStatsForCards(statsMap, cards, s.d.Cloud.LocalRoot() != "")
	active := domain.SelectActiveCards(cards, joinedStats, s.d.Clock.Now(), defaultActiveCardCap)
	rendered := domain.RenderSummary(active, domain.SummaryMaxTokens, domain.SummaryMaxLines)
	if obs.exists && domain.CanonicalText(obs.curText) == domain.CanonicalText(rendered) {
		if obs.baseTok == obs.curTok && domain.CanonicalText(obs.baseText) == domain.CanonicalText(rendered) {
			if obs.adopted || len(obs.retiredRefs) > 0 {
				if err := s.selfHealBaseline(ctx, o, scopeID, sumPath, obs.baseTok, obs.curTok, rendered, expectedEpoch); err != nil {
					return false, err
				}
			}
			s.retireSnapshots(ctx, o, scopeID, toRetire, expectedEpoch)
			return false, nil
		}
		if err := s.selfHealBaseline(ctx, o, scopeID, sumPath, obs.baseTok, obs.curTok, rendered, expectedEpoch); err != nil {
			return false, err
		}
		s.retireSnapshots(ctx, o, scopeID, toRetire, expectedEpoch)
		return false, nil
	}
	if rendered == "" && !obs.exists {
		s.retireSnapshots(ctx, o, scopeID, toRetire, expectedEpoch)
		return false, nil
	}
	// Separate DB baseline obs.baseTok from file CAS expectedFile: a 1A
	// missing-file rebuild uses expectedFile == "" even when obs.baseTok != "".
	expectedFile := ""
	if obs.exists {
		expectedFile = obs.curTok
	}
	if err := s.publishSummary(ctx, o, scopeID, sumPath, []byte(rendered), expectedFile, obs.baseTok, expectedEpoch); err != nil {
		return false, err
	}
	s.retireSnapshots(ctx, o, scopeID, toRetire, expectedEpoch)
	return false, nil
}

func (s *Service) verifyEpoch(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	return s.tx.do(ctx, func(r Repos) error {
		st, _, err := r.V2.GetState(o, scopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch != expectedEpoch {
			return domain.ErrEpochMismatch
		}
		return nil
	})
}

func firstLineSummary(body, fallback string) string {
	for line := range strings.SplitSeq(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == domain.ActiveCardsHeading {
			continue
		}
		t := strings.TrimSpace(strings.TrimLeft(trimmed, "#-* "))
		t = simplifyMarkdownLink(t)
		if t != "" {
			return truncateRunes(t, 140)
		}
	}
	return fallback
}

// simplifyMarkdownLink turns "[Title](path) — Summary" into "Title — Summary"
// so section descriptions stay human-readable for card-only summaries.
func simplifyMarkdownLink(s string) string {
	if !strings.HasPrefix(s, "[") {
		return s
	}
	mid := strings.Index(s, "](")
	if mid <= 1 {
		return s
	}
	end := strings.IndexByte(s[mid+2:], ')')
	if end < 0 {
		return s
	}
	return strings.TrimSpace(s[1:mid] + s[mid+2+end+1:])
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}
