package app

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// MigrateLegacy idempotently migrates legacy memory files (memory_summary.md,
// MEMORY.md, extensions/ad_hoc/notes/*.md), un-consolidated memory_stage1_outputs,
// and disabled legacy memory_threads into Memory v2 global/ and
// memory_cursors without deleting any legacy files or tables (Red Line 13).
func (s *Service) MigrateLegacy(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	var (
		legacyOutputs []domain.Stage1Output
		legacyThreads []Thread
	)
	if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, _ domain.MemoryState) error {
		legacyOutputs, legacyThreads = nil, nil
		var err error
		if legacyOutputs, err = r.State.ListLegacyOutputs(o); err != nil {
			return err
		}
		if legacyThreads, err = r.State.ListLegacyThreads(o); err != nil {
			return err
		}
		for _, th := range legacyThreads {
			if legacyClosed(th) {
				if _, err := r.V2.MarkCursorClosed(o, scopeID, th.Branch); err != nil {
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
			done = false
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

	// 4. Bridge legacy memory_summary.md into a pinned card when no v2 global
	// summary exists yet, then refresh the global summary and vectors when any
	// legacy cards were written.
	needRefresh := wroteAny
	if _, hasV2 := listed[domain.GlobalSummaryRelPath]; !hasV2 {
		if _, hasOld := listed[domain.SummaryFile]; hasOld {
			raw, _, err := s.d.Cloud.Read(ctx, o, domain.SummaryFile)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if inline := strings.TrimSpace(string(raw)); inline != "" {
				if err := writeMigratedCard(domain.GlobalCardsPrefix+"legacy-summary.md", domain.Card{
					ID: domain.CardIDFromSeed("migrate:summary:" + inline), Title: "Migrated Summary",
					Summary: firstLineSummary(inline, "Migrated memory summary"),
					Origin:  domain.OriginBackground, Pinned: true, UpdatedAt: now, Body: truncateCardBody(inline),
				}); err != nil {
					return err
				}
				needRefresh = true
			}
		}
	}
	if needRefresh {
		if s.d.Work != nil {
			return s.inEpoch(ctx, o, scopeID, expectedEpoch, func(ctx context.Context, tx store.Tx, _ Repos) error {
				return s.scheduleRefreshTx(ctx, tx, o, scopeID, expectedEpoch, now)
			})
		}
		return s.RefreshSummary(ctx, o, scopeID, domain.GlobalSectionID, expectedEpoch)
	}
	return nil
}

func truncateCardBody(body string) string {
	return domain.TruncateBytes(body, domain.MaxCardBytes-2048)
}
