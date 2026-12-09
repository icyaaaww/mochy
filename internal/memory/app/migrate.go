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

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

const (
	// legacyCheckedKey marks that one-shot legacy file/stage-1 migration
	// completed for this scope so Maintain/Refresh hot paths perform zero
	// legacy table reads.
	legacyCheckedKey = "sys:legacy_checked"
	// modelSeededKey marks that one-shot upgrade seeding of memory_settings.model
	// from historical memory_state.last_tool_model has run (regardless of epoch).
	modelSeededKey = "sys:model_seeded"
	// disabledForksCheckedKey marks that one-shot physical-parent disabled-branch
	// cursor closure has run (regardless of epoch, since memory_threads persists
	// across Reset).
	disabledForksCheckedKey = "sys:disabled_forks_checked"
	// restorePendingKey marks that a legacy Restore imported rows/files that
	// must be migrated even when reset_epoch > 0.
	restorePendingKey = "sys:restore_pending"
	// pendingBackfillKey records a durable FirstEnable cold-start backfill
	// request set in memory_migrated until Maintain registers visible recent
	// branches and clears the marker in the same transaction.
	pendingBackfillKey = "sys:backfill_pending"
)

// physicalAncestors returns b and every physical conv_branches.parent ancestor
// in its tree (caching TreeMap per tree). Walking physical parents rather than
// the message timeline ensures a branch forked from an inherited message still
// sees any intermediate disabled parent branch.
func physicalAncestors(ctx context.Context, br convapp.BranchRepo, tree kernel.TreeID, b kernel.BranchID, cache map[kernel.TreeID]convdomain.TreeMap) ([]kernel.BranchID, error) {
	if tree == "" || b == "" {
		return nil, nil
	}
	var (
		tm convdomain.TreeMap
		ok bool
	)
	if cache != nil {
		tm, ok = cache[tree]
	}
	if !ok {
		var err error
		tm, _, err = br.Map(ctx, tree)
		if err != nil {
			return nil, err
		}
		if cache != nil {
			cache[tree] = tm
		}
	}
	out := make([]kernel.BranchID, 0, 4)
	seen := map[kernel.BranchID]bool{}
	for cur := b; cur != "" && !seen[cur]; {
		seen[cur] = true
		out = append(out, cur)
		row, exists := tm.Rows[cur]
		if !exists {
			break
		}
		cur = row.Parent
	}
	return out, nil
}

// ensureLegacyMigrated runs three one-shot upgrade gates so hot paths perform
// zero legacy table reads:
//  1. One-shot model seeding (both epoch == 0 and epoch > 0): if
//     memory_settings.model is unset and historical last_tool_model is non-empty,
//     copy it once so upgrading desktop users without custom presets keep running.
//  2. One-shot physical-parent disabled-branch cursor closure (both epoch == 0
//     and epoch > 0, and after Restore): close any open cursor whose physical
//     conv_branches.parent ancestor is disabled in memory_threads.
//  3. Legacy file / stage-1 output migration (only on epoch == 0 or explicit
//     Restore; skipped on epoch > 0 without restorePendingKey so Reset stays clean).
func (s *Service) ensureLegacyMigrated(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	var (
		done            bool
		modelSeeded     bool
		disabledChecked bool
		restorePending  bool
	)
	if err := s.tx.do(ctx, func(r Repos) error {
		done, modelSeeded, disabledChecked, restorePending = false, false, false, false
		var err error
		if done, err = r.V2.Migrated(o, scopeID, legacyCheckedKey); err != nil {
			return err
		}
		if modelSeeded, err = r.V2.Migrated(o, scopeID, modelSeededKey); err != nil {
			return err
		}
		if disabledChecked, err = r.V2.Migrated(o, scopeID, disabledForksCheckedKey); err != nil {
			return err
		}
		restorePending, err = r.V2.Migrated(o, scopeID, restorePendingKey)
		return err
	}); err != nil {
		return err
	}
	if !modelSeeded {
		if err := s.seedLegacyModelOnce(ctx, o, scopeID, expectedEpoch); err != nil {
			return err
		}
	}
	if !disabledChecked || restorePending {
		if err := s.closeDisabledPhysicalForks(ctx, o, scopeID, expectedEpoch); err != nil {
			return err
		}
	}
	if done && !restorePending {
		return nil
	}
	if expectedEpoch > 0 && !restorePending {
		return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, _ domain.MemoryState) error {
			// Re-check restorePendingKey under LockScope in case Restore landed concurrently.
			if pending, err := r.V2.Migrated(o, scopeID, restorePendingKey); err != nil {
				return err
			} else if pending {
				return ErrBusy
			}
			_, err := r.V2.MarkMigrated(o, scopeID, legacyCheckedKey, s.d.Clock.Now())
			return err
		})
	}
	return s.migrateLegacy(ctx, o, scopeID, expectedEpoch, restorePending)
}

func (s *Service) seedLegacyModelOnce(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(txCtx context.Context, _ store.Tx, r Repos, _ domain.MemoryState) error {
		if seeded, err := r.V2.Migrated(o, scopeID, modelSeededKey); err != nil || seeded {
			return err
		}
		set, ver, err := r.Settings.Get(txCtx, o)
		if err != nil {
			return err
		}
		if set.Model() == "" {
			legacyModel, err := r.V2.GetLegacyLastToolModel(o, scopeID)
			if err != nil {
				return err
			}
			if legacyModel != "" {
				if next, changed := set.SetModel(legacyModel); changed {
					if err := r.Settings.Save(txCtx, next, ver); err != nil {
						return err
					}
				}
			}
		}
		_, err = r.V2.MarkMigrated(o, scopeID, modelSeededKey, s.d.Clock.Now())
		return err
	})
}

func (s *Service) closeDisabledPhysicalForks(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	var (
		legacyThreads []Thread
		openCursors   []kernel.BranchID
	)
	if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, _ domain.MemoryState) error {
		legacyThreads, openCursors = nil, nil
		var err error
		if legacyThreads, err = r.State.ListLegacyThreads(o); err != nil {
			return err
		}
		hasDisabled := false
		for _, th := range legacyThreads {
			if legacyClosed(th) {
				hasDisabled = true
				if _, err := r.V2.MarkCursorClosed(o, scopeID, th.Branch); err != nil {
					return err
				}
			}
		}
		if !hasDisabled {
			_, err = r.V2.MarkMigrated(o, scopeID, disabledForksCheckedKey, s.d.Clock.Now())
			return err
		}
		openCursors, err = r.V2.ListOpenCursors(o, scopeID)
		return err
	}); err != nil {
		return err
	}
	disabledBranches := map[kernel.BranchID]bool{}
	for _, th := range legacyThreads {
		if legacyClosed(th) {
			disabledBranches[th.Branch] = true
		}
	}
	if len(disabledBranches) == 0 {
		return nil
	}
	var toClose []kernel.BranchID
	if len(openCursors) > 0 && s.d.Conv != nil {
		if err := s.d.Conv.View(ctx, func(vctx context.Context, r convapp.Reads) error {
			toClose = nil
			treeCache := map[kernel.TreeID]convdomain.TreeMap{}
			for _, b := range openCursors {
				v, err := r.Branches().WriteView(vctx, b)
				if isGone(err) {
					continue
				}
				if err != nil {
					return err
				}
				ancestors, err := physicalAncestors(vctx, r.Branches(), v.Tree, b, treeCache)
				if err != nil {
					return err
				}
				closed := false
				for _, anc := range ancestors {
					if disabledBranches[anc] {
						closed = true
						break
					}
				}
				if !closed {
					for _, seg := range v.Path {
						if disabledBranches[seg.Branch] {
							closed = true
							break
						}
					}
				}
				if closed {
					toClose = append(toClose, b)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, _ domain.MemoryState) error {
		for _, b := range toClose {
			if _, err := r.V2.MarkCursorClosed(o, scopeID, b); err != nil {
				return err
			}
		}
		_, err := r.V2.MarkMigrated(o, scopeID, disabledForksCheckedKey, s.d.Clock.Now())
		return err
	})
}

// MigrateLegacy idempotently migrates legacy memory files (memory_summary.md,
// MEMORY.md, extensions/ad_hoc/notes/*.md), un-consolidated memory_stage1_outputs,
// and disabled legacy memory_threads into Memory v2 global/ and
// memory_cursors without deleting any legacy files or tables.
func (s *Service) MigrateLegacy(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64) error {
	var restorePending bool
	if err := s.tx.do(ctx, func(r Repos) (err error) {
		restorePending = false
		restorePending, err = r.V2.Migrated(o, scopeID, restorePendingKey)
		return err
	}); err != nil {
		return err
	}
	return s.migrateLegacy(ctx, o, scopeID, expectedEpoch, restorePending)
}

func (s *Service) migrateLegacy(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64, startedWithRestore bool) error {
	var (
		legacyOutputs []domain.Stage1Output
		legacyThreads []Thread
		openCursors   []kernel.BranchID
	)
	if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, _ domain.MemoryState) error {
		legacyOutputs, legacyThreads, openCursors = nil, nil, nil
		var err error
		if legacyOutputs, err = r.State.ListLegacyOutputs(o); err != nil {
			return err
		}
		if legacyThreads, err = r.State.ListLegacyThreads(o); err != nil {
			return err
		}
		hasDisabled := false
		for _, th := range legacyThreads {
			if legacyClosed(th) {
				hasDisabled = true
				if _, err := r.V2.MarkCursorClosed(o, scopeID, th.Branch); err != nil {
					return err
				}
			}
		}
		if hasDisabled {
			openCursors, err = r.V2.ListOpenCursors(o, scopeID)
			return err
		}
		return nil
	}); err != nil {
		return err
	}

	disabledBranches := map[kernel.BranchID]bool{}
	for _, th := range legacyThreads {
		if legacyClosed(th) {
			disabledBranches[th.Branch] = true
		}
	}
	// Sparse fork migration: walk physical conv_branches.parent chains (plus
	// timeline segments) for any still-open cursor and persist closed=true when
	// any ancestor is legacy-disabled.
	if len(disabledBranches) > 0 && len(openCursors) > 0 && s.d.Conv != nil {
		var toClose []kernel.BranchID
		if err := s.d.Conv.View(ctx, func(vctx context.Context, r convapp.Reads) error {
			toClose = nil
			treeCache := map[kernel.TreeID]convdomain.TreeMap{}
			for _, b := range openCursors {
				v, err := r.Branches().WriteView(vctx, b)
				if isGone(err) {
					continue
				}
				if err != nil {
					return err
				}
				ancestors, err := physicalAncestors(vctx, r.Branches(), v.Tree, b, treeCache)
				if err != nil {
					return err
				}
				closed := false
				for _, anc := range ancestors {
					if disabledBranches[anc] {
						closed = true
						break
					}
				}
				if !closed {
					for _, seg := range v.Path {
						if disabledBranches[seg.Branch] {
							closed = true
							break
						}
					}
				}
				if closed {
					toClose = append(toClose, b)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if len(toClose) > 0 {
			if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, _ domain.MemoryState) error {
				for _, b := range toClose {
					if _, err := r.V2.MarkCursorClosed(o, scopeID, b); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return err
			}
		}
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
			listed[rel], wroteAny = domain.ListedFile{Token: "migrated"}, true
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
	// summary exists yet, then refresh the global summary when any legacy cards
	// were written.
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
	if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(txCtx context.Context, tx store.Tx, r Repos, _ domain.MemoryState) error {
		curRestorePending, err := r.V2.Migrated(o, scopeID, restorePendingKey)
		if err != nil {
			return err
		}
		if !startedWithRestore && curRestorePending {
			// A concurrent Restore landed while this scan ran: retry cleanly
			// instead of masking the newly imported legacy data.
			return ErrBusy
		}
		if _, err := r.V2.MarkMigrated(o, scopeID, legacyCheckedKey, s.d.Clock.Now()); err != nil {
			return err
		}
		if curRestorePending {
			if err := r.V2.UnmarkMigrated(o, scopeID, restorePendingKey); err != nil {
				return err
			}
		}
		if needRefresh && s.d.Work != nil {
			return s.scheduleRefreshTx(txCtx, tx, o, scopeID, expectedEpoch, now)
		}
		return nil
	}); err != nil {
		return err
	}
	if needRefresh && s.d.Work == nil {
		return s.RefreshSummary(ctx, o, scopeID, domain.GlobalSectionID, expectedEpoch)
	}
	return nil
}

func truncateCardBody(body string) string {
	return domain.TruncateBytes(body, domain.MaxCardBytes-2048)
}
