package app

import (
	"context"
	"errors"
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

type cardFile struct {
	relPath string
	token   string
	card    domain.Card
}

type summaryObservation struct {
	exists   bool
	curText  string
	curTok   string
	baseText string
	baseTok  string
	diff     string
}

// loadSectionCards reads and parses all valid cards belonging to section
// (domain.GlobalSectionID or "<section-name>").
func (s *Service) loadSectionCards(ctx context.Context, o kernel.OwnerID, section string) ([]cardFile, error) {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return nil, err
	}
	var paths []string
	for p := range listed {
		if domain.IsCardRelPath(p) && domain.SectionOfRelPath(p) == section {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	out := make([]cardFile, 0, len(paths))
	for _, p := range paths {
		raw, tok, rerr := s.d.Cloud.Read(ctx, o, p)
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
		out = append(out, cardFile{relPath: p, token: tok, card: card})
	}
	return out, nil
}

// inspectSummary is the single pure observation helper used by both
// AbsorbManualEdits and refreshSummary. It pins the per-path baseline token
// LastTokens[sumPath] before reading the file, then acquires LockScope and
// verifies LastTokens[sumPath] did not move while reading (retrying up to
// maxInspectRetries times). Because both N and N-1 update last_tokens_json on
// publish, this catches concurrent publishes even during rolling upgrades.
//
// Single cleanliness rule:
//   - A missing file on disk is clean (rebuilt deterministically from cards).
//   - A file whose token matches LastTokens[sumPath] with either an Adopted
//     marker for that token or a card-only stored baseline is clean.
//   - Otherwise, UnifiedDiff(diffBase, curText) is computed off-lock under one
//     canonical normalizer (using lastText for Adopted edits so undos produce a
//     non-empty diff, and CardOnlySummary(lastText) otherwise so legacy N-1
//     inline prose surfaces as + lines). If a non-empty diff matches the exact
//     deterministic card-only render (e.g. after a desktop crash between rename
//     and DB commit), the baseline self-heals immediately in both Maintain and
//     Refresh.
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
			lastTok  string
			lastText string
			adopted  bool
			stale    bool
		)
		if err := s.tx.do(ctx, func(r Repos) error {
			lastTok, lastText, adopted, stale = "", "", false, false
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
			adopted = h.Adopted && h.Token == lastTok
			return nil
		}); err != nil {
			return summaryObservation{}, err
		}
		if stale {
			continue
		}

		base := domain.CardOnlySummary(lastText)
		obs := summaryObservation{
			exists:   exists,
			curText:  curText,
			curTok:   curTok,
			baseText: base,
			baseTok:  lastTok,
		}
		if !exists {
			return obs, nil
		}
		if curTok != "" && curTok == lastTok && (adopted || domain.CanonicalText(lastText) == domain.CanonicalText(base)) {
			return obs, nil
		}
		diffBase := base
		if adopted {
			diffBase = lastText
		}
		obs.diff = domain.UnifiedDiff(sumPath, diffBase, curText)
		if obs.diff != "" {
			// Desktop crash-after-rename recovery: if the on-disk file already
			// equals the deterministic card-only render, self-heal the baseline
			// so neither Maintain nor Refresh misreports a system write as an
			// owner edit.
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
			}
		}
		return obs, nil
	}
	return summaryObservation{}, ErrConflict
}

func (s *Service) selfHealBaseline(ctx context.Context, o kernel.OwnerID, scopeID, sumPath, observedBase, curTok, rendered string, expectedEpoch int64) error {
	return s.tx.do(ctx, func(r Repos) error {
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
		if st.LastTokens[sumPath] != observedBase {
			return ErrConflict
		}
		return saveSingleBaselineIn(r.V2, o, scopeID, st, sumPath, curTok, rendered)
	})
}

func (s *Service) renderSectionSummary(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64) (string, error) {
	cards, err := s.loadSectionCards(ctx, o, section)
	if err != nil {
		return "", err
	}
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
		return "", err
	}
	statsMap := make(map[string]domain.CardStats, len(statsList))
	for _, cs := range statsList {
		statsMap[cs.RelPath] = cs
	}
	entries := make([]domain.CardEntry, 0, len(cards))
	for _, cf := range cards {
		entries = append(entries, domain.CardEntry{RelPath: cf.relPath, Card: cf.card})
	}
	active := domain.SelectActiveCards(entries, statsMap, s.d.Clock.Now(), defaultActiveCardCap)
	return domain.RenderSummary(active, domain.SummaryMaxTokens, domain.SummaryMaxLines), nil
}

// saveSingleBaselineIn merges one summary path update into st's baseline maps
// and writes through the single V2Repo.SaveSummaryBaselines path.
func saveSingleBaselineIn(v2 V2Repo, o kernel.OwnerID, scopeID string, st domain.MemoryState, relPath, token, text string) error {
	tokens := maps.Clone(st.LastTokens)
	if tokens == nil {
		tokens = map[string]string{}
	}
	summaries := maps.Clone(st.LastGeneratedSummaries)
	if summaries == nil {
		summaries = map[string]string{}
	}
	tokens[relPath] = token
	summaries[relPath] = text
	return v2.SaveSummaryBaselines(o, scopeID, st.ResetEpoch, tokens, summaries)
}

// publishSummary is the single system write path for summary.md files.
// It uploads/hashes outside DB transactions, then in a single fenced Tx
// acquires LockScope, verifies reset_epoch and per-path baseline CAS
// (st.LastTokens[relPath] == observedBase), publishes the file, and atomically
// updates the baseline.
func (s *Service) publishSummary(ctx context.Context, o kernel.OwnerID, scopeID, relPath string, body []byte, expectedFile, observedBase string, expectedEpoch int64) error {
	publish, newTok, err := s.d.Cloud.PrepareWrite(ctx, o, relPath, body, expectedFile)
	if err != nil {
		return err
	}
	text := string(body)
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		v2 := s.d.Bind(tx).V2
		if err := v2.LockScope(o, scopeID); err != nil {
			return err
		}
		st, _, err := v2.GetState(o, scopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch != expectedEpoch {
			return domain.ErrEpochMismatch
		}
		if st.LastTokens[relPath] != observedBase {
			return ErrConflict
		}
		if err := publish(ctx, tx); err != nil {
			return err
		}
		return saveSingleBaselineIn(v2, o, scopeID, st, relPath, newTok, text)
	})
}

// AbsorbManualEdits inspects global/summary.md and all sections/*/summary.md
// via inspectSummary. Every owner deviation from the card-only baseline (and
// any unabsorbed N-1 inline prose) is packed whole-file into NormalSliceTokens
// as one UnifiedDiff(base -> current) with a matching HandedEdit pinned to the
// observed baseline token. Files that do not fit whole stay unhanded for the
// next maintenance pass so nothing is truncated and silently lost on adoption.
func (s *Service) AbsorbManualEdits(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) ([]string, map[string]domain.HandedEdit, error) {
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
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return nil, nil, err
	}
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
		usedTok        int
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
		if obs.diff == "" {
			continue
		}
		diffText := obs.diff
		tok := domain.EstimateTokens(diffText)
		if len(explicitDiffs) == 0 && tok > domain.NormalSliceTokens {
			diffText = domain.TruncateTokens(diffText, domain.NormalSliceTokens)
			tok = domain.EstimateTokens(diffText)
		} else if len(explicitDiffs) > 0 && usedTok+tok > domain.NormalSliceTokens {
			continue
		}
		usedTok += tok
		explicitDiffs = append(explicitDiffs, diffText)
		if handed == nil {
			handed = map[string]domain.HandedEdit{}
		}
		handed[sumPath] = domain.HandedEdit{
			Base:  obs.baseTok,
			Token: obs.curTok,
			Text:  obs.curText,
		}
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

func (s *Service) refreshSummaries(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) (bool, error) {
	if err := s.verifyEpoch(ctx, o, scopeID, expectedEpoch); err != nil {
		return false, err
	}
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return false, err
	}
	sections := map[string]bool{domain.GlobalSectionID: true}
	for p := range listed {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}
	skippedAny := false
	for _, sec := range slices.Sorted(maps.Keys(sections)) {
		skipped, err := s.refreshSummary(ctx, o, scopeID, sec, expectedEpoch)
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
	_, err := s.refreshSummary(ctx, o, scopeID, section, expectedEpoch)
	return err
}

// refreshSummary deterministically renders section's card-only summary.md
// (0 LLM tokens) under reset_epoch and per-path LastTokens fencing. If an
// unhanded owner edit is present it stays strictly read-only and returns
// skippedOwnerEdit=true.
func (s *Service) refreshSummary(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64) (bool, error) {
	sumPath := domain.SummaryRelPathOfSection(section)
	obs, err := s.inspectSummary(ctx, o, scopeID, section, expectedEpoch)
	if err != nil {
		return false, err
	}
	if obs.diff != "" {
		return true, nil
	}
	rendered, err := s.renderSectionSummary(ctx, o, scopeID, section, expectedEpoch)
	if err != nil {
		return false, err
	}
	if obs.exists && domain.CanonicalText(obs.curText) == domain.CanonicalText(rendered) {
		if obs.baseTok == obs.curTok && domain.CanonicalText(obs.baseText) == domain.CanonicalText(rendered) {
			return false, nil
		}
		return false, s.selfHealBaseline(ctx, o, scopeID, sumPath, obs.baseTok, obs.curTok, rendered, expectedEpoch)
	}
	if rendered == "" && !obs.exists {
		return false, nil
	}
	expectedFile := ""
	if obs.exists {
		expectedFile = obs.curTok
	}
	return false, s.publishSummary(ctx, o, scopeID, sumPath, []byte(rendered), expectedFile, obs.baseTok, expectedEpoch)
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
