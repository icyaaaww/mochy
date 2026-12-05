package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
)

const defaultActiveCardCap = 24

type cardFile struct {
	relPath string
	token   string
	card    domain.Card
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

// AbsorbManualEdits inspects global/summary.md and all sections/*/summary.md
// against memory_state's stored baselines without HTML comment markers:
//   - Missing DB baseline with existing file -> absorbs file content as baseline (never blindly overwrites).
//   - Whole-file delete with prior baseline -> regenerates deterministically from cards.
//   - Link deletion in ## Active Cards -> persists frontpage_hidden=true (never deletes card) and re-renders.
//   - Inline fact edits/deletions -> returns explicit diff strings for consolidation to update cards + supersedes.
func (s *Service) AbsorbManualEdits(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) ([]string, error) {
	var st domain.MemoryState
	if err := s.tx.do(ctx, func(r Repos) error {
		st = domain.MemoryState{}
		var err error
		st, _, err = r.V2.GetState(o, scopeID)
		return err
	}); err != nil {
		return nil, err
	}
	if st.ResetEpoch != expectedEpoch {
		return nil, domain.ErrEpochMismatch
	}
	sections := map[string]bool{domain.GlobalSectionID: true}
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return nil, err
	}
	for p := range listed {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}
	for p := range st.LastGeneratedSummaries {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}

	var explicitDiffs []string
	secNames := slices.Sorted(maps.Keys(sections))
	for _, sec := range secNames {
		sumPath := domain.SummaryRelPathOfSection(sec)
		curBytes, curTok, rerr := s.d.Cloud.Read(ctx, o, sumPath)
		exists := rerr == nil
		if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return nil, rerr
		}
		lastTok := st.LastTokens[sumPath]
		lastText := st.LastGeneratedSummaries[sumPath]

		switch {
		case !exists && lastText == "":
			continue
		case !exists && lastText != "":
			// Whole-file delete: treat as request to regenerate from cards.
			if err := s.RefreshSummary(ctx, o, scopeID, sec, expectedEpoch); err != nil {
				return nil, err
			}
		case exists && lastText == "":
			// Missing DB baseline: absorb existing summary rather than blind overwrite.
			if err := s.saveSingleBaseline(ctx, o, scopeID, expectedEpoch, sumPath, curTok, string(curBytes)); err != nil {
				return nil, err
			}
		case exists && curTok != lastTok && strings.TrimSpace(string(curBytes)) == "":
			// An emptied summary is a deleted one: regenerate it from cards.
			if err := s.refreshSummary(ctx, o, scopeID, sec, expectedEpoch, true); err != nil {
				return nil, err
			}
		case exists && curTok != lastTok:
			diff := domain.ClassifySummaryEdit(lastText, string(curBytes))
			if err := s.hideFromFrontpage(ctx, o, scopeID, expectedEpoch, diff.RemovedActivePaths); err != nil {
				return nil, err
			}
			if diff.InlineChanged {
				// The baseline stays put until a librarian run that got this
				// diff succeeds (Cleanup refreshes the summaries), so a pass
				// that cannot dispatch finds the same correction next time.
				explicitDiffs = append(explicitDiffs, fmt.Sprintf("File: %s\n%s", sumPath, diff.InlineDiff))
				continue
			}
			if err := s.RefreshSummary(ctx, o, scopeID, sec, expectedEpoch); err != nil {
				return nil, err
			}
		}
	}
	return explicitDiffs, nil
}

// hideFromFrontpage persists that the owner removed paths from a summary's
// Active Cards, under the reset_epoch fence.
func (s *Service) hideFromFrontpage(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	now := s.d.Clock.Now()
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
		for _, p := range paths {
			if err := r.V2.SetFrontpageHidden(o, scopeID, p, true, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// RefreshSummaries refreshes the global summary and every section's after a
// librarian run succeeded, taking in the owner's edits it was handed.
func (s *Service) RefreshSummaries(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return err
	}
	sections := map[string]bool{domain.GlobalSectionID: true}
	for p := range listed {
		if sec := domain.SectionOfRelPath(p); sec != "" {
			sections[sec] = true
		}
	}
	for _, sec := range slices.Sorted(maps.Keys(sections)) {
		if err := s.refreshSummary(ctx, o, scopeID, sec, expectedEpoch, true); err != nil {
			return err
		}
	}
	return nil
}

// RefreshSummary refreshes section's summary without taking in an owner's
// edit no librarian run has seen: see refreshSummary.
func (s *Service) RefreshSummary(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64) error {
	return s.refreshSummary(ctx, o, scopeID, section, expectedEpoch, false)
}

// refreshSummary deterministically refreshes ## Active Cards for section
// (0 LLM tokens) under reset_epoch fencing and updates memory_state baselines.
//
// A summary the owner changed since its baseline keeps the change: links the
// owner deleted are hidden first; and unless accept is set (the edit reached a
// librarian run, or the owner emptied the file), an inline edit leaves the
// file and its baseline as they are, for the next maintenance pass to hand on.
func (s *Service) refreshSummary(ctx context.Context, o kernel.OwnerID, scopeID, section string, expectedEpoch int64, accept bool) error {
	sumPath := domain.SummaryRelPathOfSection(section)
	cards, err := s.loadSectionCards(ctx, o, section)
	if err != nil {
		return err
	}
	var (
		st        domain.MemoryState
		statsList []domain.CardStats
	)
	if err := s.tx.do(ctx, func(r Repos) error {
		st, statsList = domain.MemoryState{}, nil
		var err error
		if st, _, err = r.V2.GetState(o, scopeID); err != nil {
			return err
		}
		statsList, err = r.V2.ListCardStats(o, scopeID)
		return err
	}); err != nil {
		return err
	}
	if st.ResetEpoch != expectedEpoch {
		return domain.ErrEpochMismatch
	}
	statsMap := make(map[string]domain.CardStats, len(statsList))
	for _, cs := range statsList {
		statsMap[cs.RelPath] = cs
	}

	entries := make([]domain.CardEntry, 0, len(cards))
	for _, cf := range cards {
		entries = append(entries, domain.CardEntry{RelPath: cf.relPath, Card: cf.card})
	}
	curBytes, curTok, rerr := s.d.Cloud.Read(ctx, o, sumPath)
	exists := rerr == nil
	if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		return rerr
	}
	inline := ""
	if exists {
		inline, _ = domain.SplitSummary(string(curBytes))
		if last := st.LastGeneratedSummaries[sumPath]; last != "" && curTok != st.LastTokens[sumPath] {
			diff := domain.ClassifySummaryEdit(last, string(curBytes))
			if err := s.hideFromFrontpage(ctx, o, scopeID, expectedEpoch, diff.RemovedActivePaths); err != nil {
				return err
			}
			if diff.InlineChanged && !accept {
				return nil
			}
			for _, p := range diff.RemovedActivePaths {
				cs := statsMap[p]
				cs.FrontpageHidden = true
				statsMap[p] = cs
			}
		}
	}
	active := domain.SelectActiveCards(entries, statsMap, s.d.Clock.Now(), defaultActiveCardCap)
	rendered := domain.RenderSummary(inline, active, domain.SummaryMaxTokens, domain.SummaryMaxLines)
	if rendered == "" && !exists {
		return nil
	}
	if exists && string(curBytes) == rendered {
		return s.saveSingleBaseline(ctx, o, scopeID, expectedEpoch, sumPath, curTok, rendered)
	}
	expectedTok := ""
	if exists {
		expectedTok = curTok
	}
	if err := s.writeFenced(ctx, o, scopeID, sumPath, []byte(rendered), expectedTok, expectedEpoch); err != nil {
		return err
	}
	// An edit that lands between the write and this read keeps no token, so
	// the next absorb compares it with what was written.
	after, newTok, err := s.d.Cloud.Read(ctx, o, sumPath)
	if err != nil {
		return err
	}
	if string(after) != rendered {
		newTok = ""
	}
	return s.saveSingleBaseline(ctx, o, scopeID, expectedEpoch, sumPath, newTok, rendered)
}

func (s *Service) saveSingleBaseline(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64, relPath, token, body string) error {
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
		tokens := maps.Clone(st.LastTokens)
		if tokens == nil {
			tokens = map[string]string{}
		}
		summaries := maps.Clone(st.LastGeneratedSummaries)
		if summaries == nil {
			summaries = map[string]string{}
		}
		tokens[relPath] = token
		summaries[relPath] = body
		return r.V2.SaveSummaryBaselines(o, scopeID, expectedEpoch, tokens, summaries)
	})
}

// RetractBranch removes facts solely backed by taintedBranch (via card
// sources.branch_id), strips taintedBranch from multi-source cards (keeping
// facts corroborated by clean branches), and refreshes affected summaries and
// vector embeddings.
func (s *Service) RetractBranch(ctx context.Context, o kernel.OwnerID, scopeID string, taintedBranch kernel.BranchID, expectedEpoch int64) error {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return err
	}
	affectedSections := map[string]bool{}
	var paths []string
	for p := range listed {
		if domain.IsCardRelPath(p) {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range paths {
		raw, tok, rerr := s.d.Cloud.Read(ctx, o, p)
		if errors.Is(rerr, fs.ErrNotExist) {
			continue
		}
		if rerr != nil {
			return rerr
		}
		card, perr := domain.ParseCard(raw)
		if perr != nil {
			s.d.Log.WarnContext(ctx, "memory: retraction skips an unreadable card", "owner", o, "path", p, "err", perr)
			continue
		}
		if domain.HasOnlySourceBranch(card, taintedBranch) {
			if err := s.verifyEpoch(ctx, o, scopeID, expectedEpoch); err != nil {
				return err
			}
			if derr := s.d.Cloud.Delete(ctx, o, p, tok); derr != nil && !errors.Is(derr, fs.ErrNotExist) {
				return derr
			}
			if err := s.tx.do(ctx, func(r Repos) error {
				return r.V2.DeleteCardStats(o, scopeID, p)
			}); err != nil {
				return err
			}
			if err := s.d.Vectors.Delete(ctx, o, scopeID, p); err != nil {
				s.d.Log.WarnContext(ctx, "memory: delete retracted vector", "owner", o, "path", p, "err", err)
			}
			if sec := domain.SectionOfRelPath(p); sec != "" {
				affectedSections[sec] = true
			}
			continue
		}
		if updated, changed := domain.RemoveSourceBranch(card, taintedBranch); changed {
			updated.UpdatedAt = s.d.Clock.Now().UTC()
			encoded, ferr := domain.FormatCard(updated)
			if ferr != nil {
				return ferr
			}
			if err := s.writeFenced(ctx, o, scopeID, p, encoded, tok, expectedEpoch); err != nil {
				return err
			}
			if sec := domain.SectionOfRelPath(p); sec != "" {
				affectedSections[sec] = true
			}
		}
	}
	for _, sec := range slices.Sorted(maps.Keys(affectedSections)) {
		if err := s.RefreshSummary(ctx, o, scopeID, sec, expectedEpoch); err != nil {
			return err
		}
	}
	return s.SyncVectors(ctx, o, scopeID)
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

// SyncVectors rebuilds/updates optional vector embeddings for all cards when
// VectorIndex is enabled (no-op when NoopVectorIndex).
func (s *Service) SyncVectors(ctx context.Context, o kernel.OwnerID, scopeID string) error {
	if !s.cfg.VectorPreRecall {
		return nil
	}
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return err
	}
	// Every card is read before the index is touched, so a failed read
	// leaves the previous index in place.
	var cards []domain.CardEntry
	toks := map[string]string{}
	for _, p := range slices.Sorted(maps.Keys(listed)) {
		if !domain.IsCardRelPath(p) {
			continue
		}
		raw, tok, err := s.d.Cloud.Read(ctx, o, p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		card, err := domain.ParseCard(raw)
		if err != nil {
			s.d.Log.WarnContext(ctx, "memory: skip invalid card for vectors", "owner", o, "path", p, "err", err)
			continue
		}
		cards, toks[p] = append(cards, domain.CardEntry{RelPath: p, Card: card}), tok
	}
	// The index is rebuilt from the cards present, so a card deleted by hand
	// leaves no vector behind, and a superseded card is never recalled.
	if err := s.d.Vectors.DeleteScope(ctx, o, scopeID); err != nil {
		return err
	}
	superseded := domain.Superseded(cards)
	for _, c := range cards {
		vec := domain.EmbedText(c.Card.Title + "\n" + c.Card.Summary + "\n" + c.Card.Body)
		if len(vec) == 0 || superseded[c.Card.ID] {
			continue
		}
		if err := s.d.Vectors.Upsert(ctx, domain.VectorRecord{Owner: o, ScopeID: scopeID, RelPath: c.RelPath, ContentToken: toks[c.RelPath],
			Section: domain.SectionOfRelPath(c.RelPath), Embedding: vec}); err != nil {
			return err
		}
	}
	return nil
}

// MigrateLegacy idempotently migrates legacy memory files (memory_summary.md,
// MEMORY.md, extensions/ad_hoc/notes/*.md), un-consolidated memory_stage1_outputs,
// and disabled/polluted legacy memory_threads into Memory v2 global/ and
// memory_cursors without deleting any legacy files or tables (Red Line 13).
func (s *Service) MigrateLegacy(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	var (
		legacyOutputs []domain.Stage1Output
		legacyThreads []Thread
	)
	if err := s.tx.do(ctx, func(r Repos) error {
		legacyOutputs, legacyThreads = nil, nil
		var err error
		if legacyOutputs, err = r.State.ListLegacyOutputs(o); err != nil {
			return err
		}
		if legacyThreads, err = r.State.ListLegacyThreads(o); err != nil {
			return err
		}
		for _, th := range legacyThreads {
			if legacyGated(th) {
				if _, err := r.V2.MarkCursorTainted(o, scopeID, th.Branch); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}

	branchOf := make(map[string]kernel.BranchID, len(legacyThreads))
	for _, th := range legacyThreads {
		branchOf[th.Source] = th.Branch
	}
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return err
	}
	now := s.d.Clock.Now().UTC()
	wroteAny := false

	// Each legacy item becomes its card once: one the owner deleted later
	// stays deleted.
	writeMigratedCard := func(rel string, c domain.Card) error {
		var done bool
		if err := s.tx.do(ctx, func(r Repos) (err error) {
			done, err = r.V2.Migrated(o, scopeID, c.ID)
			return err
		}); err != nil || done {
			return err
		}
		if _, exists := listed[rel]; !exists {
			raw, err := domain.FormatCard(c)
			if err != nil {
				return err
			}
			err = s.writeFenced(ctx, o, scopeID, rel, raw, "", expectedEpoch)
			if err != nil && !errors.Is(err, ErrConflict) {
				return err
			}
			listed[rel], wroteAny = "migrated", true
		}
		return s.tx.do(ctx, func(r Repos) error {
			_, err := r.V2.MarkMigrated(o, scopeID, c.ID, s.d.Clock.Now())
			return err
		})
	}

	// 1. Migrate MEMORY.md if present.
	if _, ok := listed["MEMORY.md"]; ok {
		raw, _, err := s.d.Cloud.Read(ctx, o, "MEMORY.md")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if body := strings.TrimSpace(string(raw)); body != "" {
			if err := writeMigratedCard(domain.GlobalCardsPrefix+"legacy-memory.md", domain.Card{
				ID: domain.CardIDFromSeed("migrate:MEMORY.md:" + body), Title: "Migrated Memory",
				Summary: firstLineSummary(body, "Migrated long-term memory"),
				Origin:  domain.OriginBackground, UpdatedAt: now, Body: truncateCardBody(body),
			}); err != nil {
				return err
			}
		}
	}

	// 2. Migrate extensions/ad_hoc/notes/*.md (content-hashed so re-upgrades pick up rollback-period notes).
	for _, p := range slices.Sorted(maps.Keys(listed)) {
		if !strings.HasPrefix(p, domain.NotesDir+"/") || !strings.HasSuffix(p, ".md") {
			continue
		}
		raw, _, err := s.d.Cloud.Read(ctx, o, p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		body := strings.TrimSpace(string(raw))
		if body == "" {
			continue
		}
		stem := domain.Slugify(strings.TrimSuffix(path.Base(p), ".md"))
		id := domain.CardIDFromSeed("migrate:note:" + p + ":" + body)
		rel := domain.GlobalCardsPrefix + "legacy-note-" + stem + "-" + strings.TrimPrefix(id, "c-")[:6] + ".md"
		if err := writeMigratedCard(rel, domain.Card{
			ID: id, Title: "Ad-hoc Note: " + stem, Summary: firstLineSummary(body, "Migrated ad-hoc note"),
			Origin: domain.OriginExplicit, UpdatedAt: now, Body: truncateCardBody(body),
		}); err != nil {
			return err
		}
	}

	// 3. Migrate un-consolidated stage-1 outputs from DB.
	for _, out := range legacyOutputs {
		body := strings.TrimSpace(out.Summary)
		if body == "" {
			body = strings.TrimSpace(out.RawMemory)
		}
		if body == "" {
			continue
		}
		stem := domain.Slugify(out.ThreadID)
		if out.Slug != "" {
			stem = domain.Slugify(out.Slug)
		}
		id := domain.CardIDFromSeed("migrate:stage1:" + out.ThreadID)
		rel := domain.GlobalCardsPrefix + "legacy-s1-" + stem + "-" + strings.TrimPrefix(id, "c-")[:6] + ".md"
		updated := now
		if out.GeneratedAt > 0 {
			updated = time.Unix(out.GeneratedAt, 0).UTC()
		}
		card := domain.Card{
			ID: id, Title: "Migrated Session: " + stem, Summary: firstLineSummary(body, "Migrated session summary"),
			Origin: domain.OriginBackground, UpdatedAt: updated, Body: truncateCardBody(body),
		}
		// The session's branch keeps the card traceable and retractable.
		if b, ok := branchOf[out.ThreadID]; ok {
			card.Sources = []domain.CardSource{{BranchID: string(b)}}
		}
		if err := writeMigratedCard(rel, card); err != nil {
			return err
		}
	}

	// 4. Bridge legacy memory_summary.md into global/summary.md if absent;
	// its facts also get a card of their own, so no inline fact is an orphan.
	if _, hasV2 := listed[domain.GlobalSummaryRelPath]; !hasV2 {
		inline := ""
		if _, hasOld := listed[domain.SummaryFile]; hasOld {
			raw, _, err := s.d.Cloud.Read(ctx, o, domain.SummaryFile)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			inline = strings.TrimSpace(string(raw))
		}
		if inline != "" {
			if err := writeMigratedCard(domain.GlobalCardsPrefix+"legacy-summary.md", domain.Card{
				ID: domain.CardIDFromSeed("migrate:summary:" + inline), Title: "Migrated Summary",
				Summary: firstLineSummary(inline, "Migrated memory summary"),
				Origin:  domain.OriginBackground, UpdatedAt: now, Body: truncateCardBody(inline),
			}); err != nil {
				return err
			}
		}
		if inline != "" || wroteAny {
			if inline != "" {
				if err := s.writeFenced(ctx, o, scopeID, domain.GlobalSummaryRelPath, []byte(inline+"\n"), "", expectedEpoch); err != nil && !errors.Is(err, ErrConflict) {
					return err
				}
			}
			if err := s.RefreshSummary(ctx, o, scopeID, domain.GlobalSectionID, expectedEpoch); err != nil {
				return err
			}
			return s.SyncVectors(ctx, o, scopeID)
		}
	} else if wroteAny {
		if err := s.RefreshSummary(ctx, o, scopeID, domain.GlobalSectionID, expectedEpoch); err != nil {
			return err
		}
		return s.SyncVectors(ctx, o, scopeID)
	}
	return nil
}

func firstLineSummary(body, fallback string) string {
	for line := range strings.SplitSeq(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(strings.TrimLeft(line, "#-* "))
		if t != "" {
			if len(t) > 140 {
				return t[:140]
			}
			return t
		}
	}
	return fallback
}

func truncateCardBody(body string) string {
	return domain.TruncateBytes(body, domain.MaxCardBytes-2048)
}
