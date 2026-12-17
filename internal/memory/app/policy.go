package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/toolrt"
)

const onReadTouchTimeout = 2 * time.Second

// matchesLocalWorld reports whether worldKey, in a run of owner, belongs to
// the host the local memory directory lives on. With a LocalInstall
// (desktop), only the worlds of owner's local machine on that install
// match; otherwise only the unprefixed local root world ("") does. Remote
// machines ("machine:...") and containers ("docker:...") never match.
func (s *Service) matchesLocalWorld(owner kernel.OwnerID, worldKey string) bool {
	if s.d.LocalInstall != "" {
		local := machinedomain.LocalMachineID(owner, s.d.LocalInstall)
		return strings.HasPrefix(worldKey, machinedomain.WorldKeyPrefix(owner, local))
	}
	return worldKey == ""
}

// ResolvePathPolicy returns the per-run toolrt.PathPolicy (zero DB queries):
//   - All runs: summary.md paths under the memory root are declaratively denied
//     via DenyWrite (case-folded with single-segment wildcard for
//     sections/*/summary.md).
//   - Maintenance runs (trusted built-in preset): add AllowOnly jail to
//     <mem_root>, bind LocalWorld when configured, attach ValidateWrite card
//     guard and slotCheck Commit fence, and leave OnRead nil (0 stats writes).
//   - Non-maintenance hidden runs: DenyWrite + foregroundCardCommit, OnRead nil.
//   - Visible foreground and delegated runs: DenyWrite + foregroundCardCommit
//     (enqueues idempotent memory.refresh on card write/delete) + OnRead
//     (single-step last_used_at LRU touch after delivered card reads).
func (s *Service) ResolvePathPolicy(_ context.Context, req toolrt.PathPolicyReq) (*toolrt.PathPolicy, error) {
	root := s.memRootRule()
	deny := memoryDenyWriteRules(root)
	if isMaintenanceSource(req.SourceKind, req.SourceID) {
		p := toolrt.AllowOnlyPaths(root)
		p.DenyWrite = deny
		p.World = s.d.LocalWorld
		p.ValidateWrite = s.maintenanceCardValidateWrite(req.Owner)
		p.Commit = s.slotCheck(req.Owner, req.Run)
		return p, nil
	}
	p := &toolrt.PathPolicy{
		DenyWrite: deny,
		Commit:    s.foregroundCardCommit(req.Owner),
	}
	if !req.Hidden {
		p.OnRead = s.foregroundCardOnRead(req.Owner)
	}
	return p, nil
}

func memoryDenyWriteRules(root toolrt.PathRule) []toolrt.PathRule {
	prefix := strings.TrimRight(filepath.ToSlash(root.Prefix), "/")
	join := func(rel string) string {
		if prefix == "" {
			return rel
		}
		return prefix + "/" + rel
	}
	return []toolrt.PathRule{
		{Space: root.Space, Prefix: join(domain.GlobalSummaryRelPath), FoldCase: true},
		{Space: root.Space, Prefix: join(domain.LegacyGlobalPrefix + domain.V2SummaryFilename), FoldCase: true},
		{Space: root.Space, Prefix: join(domain.SectionsPrefix + "*/" + domain.V2SummaryFilename), FoldCase: true},
		// Keep legacy snapshot directory write-protected for one release window
		// so foreground/maintenance runs cannot corrupt N-1 rollback files.
		{Space: root.Space, Prefix: join("_internal/manual-edits"), FoldCase: true},
	}
}

func (s *Service) memRootRule() toolrt.PathRule {
	if local := s.d.Cloud.LocalRoot(); local != "" {
		return toolrt.PathRule{Space: toolrt.PathSpaceWorld, Prefix: local}
	}
	return toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: domain.CloudRoot}
}

// slotCheck is the commit check of a librarian run's writes: run must still
// hold its owner's maintenance slot. Reset frees the slot in the Tx that
// advances reset_epoch, so a write the reset overtook does not land. Inside a
// cloud entry's Tx the scope lock orders the check against a concurrent reset.
func (s *Service) slotCheck(o kernel.OwnerID, run kernel.RunID) func(context.Context, store.Tx, toolrt.WriteCommit, func() error) error {
	check := func(r Repos) error {
		if err := r.V2.LockScope(o, domain.DefaultScopeID); err != nil {
			return err
		}
		st, _, err := r.V2.GetState(o, domain.DefaultScopeID)
		if err != nil {
			return err
		}
		if !holdsSlot(st, run) {
			return fmt.Errorf("%w: run %s no longer holds the memory maintenance slot", toolrt.ErrPathDenied, run)
		}
		return nil
	}
	return func(ctx context.Context, tx store.Tx, _ toolrt.WriteCommit, publish func() error) error {
		if tx != nil {
			return check(s.d.Bind(tx))
		}
		// The host file is put in place under the scope lock, so a reset
		// either comes first and refuses it or comes after and removes it.
		return s.tx.do(ctx, func(r Repos) error {
			if err := check(r); err != nil || publish == nil {
				return err
			}
			return publish()
		})
	}
}

// maintenanceCardValidateWrite validates background maintenance writes to
// memory cards before they land (zero DB queries):
//   - Non-card paths and valid cards pass silently.
//   - Creating an invalid card or turning a valid card invalid is refused.
//   - Editing an already-invalid card is permitted with a warning only when
//     the edit strictly reduces its byte size (allowing iterative repair).
func (s *Service) maintenanceCardValidateWrite(o kernel.OwnerID) func(context.Context, toolrt.WriteValidation) (string, error) {
	root := s.memRootRule()
	return func(_ context.Context, ev toolrt.WriteValidation) (string, error) {
		rel, isCard := s.matchMaintenanceCardTarget(o, root, ev.Space, ev.WorldKey, ev.Target)
		if !isCard {
			return "", nil
		}
		_, newErr := domain.ParseCard(ev.NewData)
		if newErr == nil {
			return "", nil
		}
		oldInvalid := false
		if ev.OldExists {
			if ev.OldSize > domain.MaxCardBytes {
				oldInvalid = true
			} else {
				_, oldErr := domain.ParseCard(ev.OldData)
				oldInvalid = oldErr != nil
			}
		}
		if oldInvalid && int64(len(ev.NewData)) < ev.OldSize {
			return fmt.Sprintf("Warning: %s was saved (%d -> %d bytes) but is still invalid (%v) and excluded from summary.md; continue shrinking to <= %d bytes with valid frontmatter or split it into multiple cards.", rel, ev.OldSize, len(ev.NewData), newErr, domain.MaxCardBytes), nil
		}
		return "", fmt.Errorf("memory card %s rejected (%d bytes, max %d): %w; trim or split into focused cards before saving", rel, len(ev.NewData), domain.MaxCardBytes, newErr)
	}
}

func (s *Service) scheduleRefreshIfEnabledTx(ctx context.Context, tx store.Tx, o kernel.OwnerID, now time.Time) error {
	r := s.d.Bind(tx)
	enabled, err := r.V2.SettingsEnabled(ctx, o)
	if err != nil || !enabled {
		return err
	}
	if err := r.V2.LockScope(o, domain.DefaultScopeID); err != nil {
		return err
	}
	epoch, err := r.V2.GetResetEpoch(o, domain.DefaultScopeID)
	if err != nil {
		return err
	}
	return s.scheduleRefreshTx(ctx, tx, o, domain.DefaultScopeID, epoch, now)
}

// foregroundCardCommit schedules an idempotent memory.refresh whenever a
// foreground Write, Edit, cloud_push, or delete_object mutates a card under
// global/cards/*.md or sections/*/cards/*.md. Non-card paths incur zero SQL.
// On Cloud, the refresh is enqueued inside the same metadata transaction; on
// Desktop, an idempotent refresh is enqueued before publish() so a crash right
// after local disk publish still heals on restart, and rescheduled after
// publish() in case an earlier worker raced ahead.
func (s *Service) foregroundCardCommit(o kernel.OwnerID) func(context.Context, store.Tx, toolrt.WriteCommit, func() error) error {
	root := s.memRootRule()
	return func(ctx context.Context, tx store.Tx, ev toolrt.WriteCommit, publish func() error) error {
		_, isCard := s.matchCardTarget(o, root, ev.Space, ev.WorldKey, ev.Target)
		if tx != nil {
			if !isCard || s.d.Work == nil {
				return nil
			}
			return s.scheduleRefreshIfEnabledTx(ctx, tx, o, s.d.Clock.Now())
		}
		scheduleLocal := func() {
			if !isCard || s.d.Work == nil {
				return
			}
			now := s.d.Clock.Now()
			if err := s.d.DB.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
				return s.scheduleRefreshIfEnabledTx(txCtx, tx, o, now)
			}); err != nil {
				s.d.Log.WarnContext(ctx, "memory: schedule refresh for local card write", "owner", o, "target", ev.Target, "err", err)
			}
		}
		scheduleLocal()
		if publish != nil {
			if err := publish(); err != nil {
				return err
			}
		}
		scheduleLocal()
		return nil
	}
}

// foregroundCardOnRead records a monotonic last_used_at LRU touch after a
// foreground or delegated Read delivers a non-empty memory card body and
// releases its file lock. Non-card and remote-world paths incur zero DB work.
func (s *Service) foregroundCardOnRead(o kernel.OwnerID) func(context.Context, toolrt.ReadEvent) {
	root := s.memRootRule()
	return func(ctx context.Context, ev toolrt.ReadEvent) {
		rel, ok := s.matchCardTarget(o, root, ev.Space, ev.WorldKey, ev.Target)
		if !ok || s.d.Clock == nil {
			return
		}
		usedAt := s.d.Clock.Now()
		tctx, cancel := kernel.ClockTimeout(context.WithoutCancel(ctx), s.d.Clock, onReadTouchTimeout)
		defer cancel()
		if err := s.d.DB.InTx(tctx, func(txCtx context.Context, tx store.Tx) error {
			r := s.d.Bind(tx)
			on, err := r.V2.SettingsEnabled(txCtx, o)
			if err != nil || !on {
				return err
			}
			if busy, err := s.resetBusy(txCtx, tx, o); err != nil || busy {
				return err
			}
			return r.V2.TouchCardUsed(o, domain.DefaultScopeID, rel, usedAt, usedAt)
		}); err != nil {
			s.d.Log.WarnContext(ctx, "memory: touch card last_used_at", "owner", o, "path", rel, "err", err)
		}
	}
}

// matchMaintenanceCardTarget matches memory card targets for maintenance runs.
// Maintenance policies bind LocalWorld (an unprefixed rootfs world whose
// WorldKey is ""), so on local host roots it accepts both "" and
// matchesLocalWorld(o, worldKey), while foreground hooks continue using strict
// matchCardTarget.
func (s *Service) matchMaintenanceCardTarget(o kernel.OwnerID, root toolrt.PathRule, space toolrt.PathSpace, worldKey, target string) (string, bool) {
	if space != root.Space {
		return "", false
	}
	foldCase := root.Space == toolrt.PathSpaceWorld
	if foldCase && worldKey != "" && !s.matchesLocalWorld(o, worldKey) {
		return "", false
	}
	rel, ok := relUnderRootFold(root.Space, target, root.Prefix, foldCase)
	if !ok {
		return "", false
	}
	canon, ok := canonicalCardRelPath(rel, foldCase)
	if !ok || domain.ValidateRelPath(canon) != nil {
		return "", false
	}
	return canon, true
}

func (s *Service) matchCardTarget(o kernel.OwnerID, root toolrt.PathRule, space toolrt.PathSpace, worldKey, target string) (string, bool) {
	if space != root.Space {
		return "", false
	}
	foldCase := root.Space == toolrt.PathSpaceWorld
	if foldCase && !s.matchesLocalWorld(o, worldKey) {
		return "", false
	}
	rel, ok := relUnderRootFold(root.Space, target, root.Prefix, foldCase)
	if !ok {
		return "", false
	}
	canon, ok := canonicalCardRelPath(rel, foldCase)
	if !ok || domain.ValidateRelPath(canon) != nil {
		return "", false
	}
	return canon, true
}

func relUnderRootFold(space toolrt.PathSpace, target, root string, foldCase bool) (string, bool) {
	if !foldCase {
		return toolrt.RelUnderRoot(space, target, root)
	}
	if strings.ContainsRune(target, 0) || target == "" || root == "" {
		return "", false
	}
	cleanTarget := filepath.ToSlash(filepath.Clean(target))
	cleanRoot := strings.TrimRight(filepath.ToSlash(filepath.Clean(root)), "/")
	if len(cleanTarget) <= len(cleanRoot) || cleanTarget[len(cleanRoot)] != '/' {
		return "", false
	}
	if !strings.EqualFold(cleanTarget[:len(cleanRoot)], cleanRoot) {
		return "", false
	}
	return cleanTarget[len(cleanRoot)+1:], true
}

// canonicalCardRelPath validates that rel is a memory card path via
// domain.IsCardRelPath (single source of truth, including rejecting reserved
// underscore sections and non-.md extensions). When foldCase is true (local
// host filesystem), structural directory segments (global, sections, cards)
// are normalized to lowercase before delegating to domain.IsCardRelPath.
func canonicalCardRelPath(rel string, foldCase bool) (string, bool) {
	if !foldCase {
		return rel, domain.IsCardRelPath(rel)
	}
	parts := strings.Split(rel, "/")
	switch len(parts) {
	case 3:
		if strings.EqualFold(parts[0], domain.GlobalDir) && strings.EqualFold(parts[1], domain.CardsSubdir) {
			parts[0], parts[1] = domain.GlobalDir, domain.CardsSubdir
		}
	case 4:
		if strings.EqualFold(parts[0], domain.SectionsDir) && strings.EqualFold(parts[2], domain.CardsSubdir) {
			parts[0], parts[2] = domain.SectionsDir, domain.CardsSubdir
		}
	}
	norm := strings.Join(parts, "/")
	if !domain.IsCardRelPath(norm) {
		return "", false
	}
	return norm, true
}
