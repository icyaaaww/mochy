package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/toolrt"
)

const beginReadFinishTimeout = 2 * time.Second

// SetLocalWorldPrefix updates the trusted local machine WorldKey prefix used
// to isolate Desktop memory card reads/writes from remote paired machines and
// Docker containers.
func (s *Service) SetLocalWorldPrefix(prefix string) {
	s.localWorldMu.Lock()
	s.localWorldPrefix = prefix
	s.localWorldMu.Unlock()
}

func (s *Service) getLocalWorldPrefix() string {
	s.localWorldMu.RLock()
	p := s.localWorldPrefix
	s.localWorldMu.RUnlock()
	return p
}

// matchesLocalWorld reports whether worldKey belongs to the local host where
// LocalRoot lives. When LocalWorldPrefix is configured (Desktop), only worlds
// carrying that exact owner+localMachineID prefix match; otherwise only the
// unprefixed local root world ("") matches, strictly rejecting remote machines
// ("machine:...") and containers ("docker:...").
func (s *Service) matchesLocalWorld(worldKey string) bool {
	if prefix := s.getLocalWorldPrefix(); prefix != "" {
		return strings.HasPrefix(worldKey, prefix)
	}
	return worldKey == ""
}

// ResolvePathPolicy returns the per-run toolrt.PathPolicy (zero DB queries):
//   - All runs: summary.md and _internal/manual-edits paths under the memory
//     root are declaratively denied via DenyWrite (case-folded with single-
//     segment wildcard for sections/*/summary.md).
//   - Maintenance runs (trusted built-in preset): add AllowOnly jail to
//     <mem_root>, bind LocalWorld when configured, attach slotCheck Commit
//     fence, and leave BeginRead nil (0 stats writes).
//   - Non-maintenance hidden runs: DenyWrite + foregroundCardCommit, BeginRead nil.
//   - Visible foreground and delegated runs: DenyWrite + foregroundCardCommit
//     (enqueues idempotent memory.refresh on card write/delete) + BeginRead
//     (two-step epoch-fenced last_used_at LRU touch for delivered card reads).
func (s *Service) ResolvePathPolicy(_ context.Context, req toolrt.PathPolicyReq) (*toolrt.PathPolicy, error) {
	root := s.memRootRule()
	deny := memoryDenyWriteRules(root)
	if isMaintenanceSource(req.SourceKind, req.SourceID) {
		p := toolrt.AllowOnlyPaths(root)
		p.DenyWrite = deny
		p.World = s.d.LocalWorld
		p.Commit = s.slotCheck(req.Owner, req.Run)
		return p, nil
	}
	p := &toolrt.PathPolicy{
		DenyWrite: deny,
		Commit:    s.foregroundCardCommit(req.Owner),
	}
	if !req.Hidden {
		p.BeginRead = s.foregroundCardBeginRead(req.Owner)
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
		{Space: root.Space, Prefix: join(strings.TrimRight(domain.ManualEditSnapshotPrefix, "/")), FoldCase: true},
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

// foregroundCardCommit schedules an idempotent memory.refresh whenever a
// foreground Write, Edit, cloud_push, or delete_object mutates a card under
// global/cards/*.md or sections/*/cards/*.md. Non-card paths incur zero SQL.
// On Cloud, the refresh is enqueued inside the same metadata transaction; on
// Desktop, it is enqueued strictly after publish() returns nil.
func (s *Service) foregroundCardCommit(o kernel.OwnerID) func(context.Context, store.Tx, toolrt.WriteCommit, func() error) error {
	root := s.memRootRule()
	return func(ctx context.Context, tx store.Tx, ev toolrt.WriteCommit, publish func() error) error {
		_, isCard := s.matchCardTarget(root, ev.Space, ev.WorldKey, ev.Target)
		if tx != nil {
			if !isCard || s.d.Work == nil {
				return nil
			}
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
			return s.scheduleRefreshTx(ctx, tx, o, domain.DefaultScopeID, epoch, s.d.Clock.Now())
		}
		if publish != nil {
			if err := publish(); err != nil {
				return err
			}
		}
		if !isCard || s.d.Work == nil {
			return nil
		}
		now := s.d.Clock.Now()
		if err := s.d.DB.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
			r := s.d.Bind(tx)
			enabled, err := r.V2.SettingsEnabled(txCtx, o)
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
			return s.scheduleRefreshTx(txCtx, tx, o, domain.DefaultScopeID, epoch, now)
		}); err != nil {
			s.d.Log.WarnContext(ctx, "memory: schedule refresh after local card write", "owner", o, "target", ev.Target, "err", err)
		}
		return nil
	}
}

// foregroundCardBeginRead implements the two-step epoch-fenced LRU touch for
// foreground/delegated card reads:
//  1. Before lockFile: pure in-memory path + local-world check returns nil
//     with 0 DB queries for non-card reads. Only for matching memory cards,
//     takes a read-only snapshot of (snapEpoch, enabled, resetBusy).
//  2. After closing the reader, releasing lockFile, and confirming non-empty
//     card body delivery: runs a bounded InTx verifying LockScope +
//     st.ResetEpoch == snapEpoch + !resetBusy + enabled before monotonically
//     advancing memory_card_stats.last_used_at.
func (s *Service) foregroundCardBeginRead(o kernel.OwnerID) func(context.Context, toolrt.ReadEvent) func(context.Context, time.Time) {
	root := s.memRootRule()
	return func(ctx context.Context, ev toolrt.ReadEvent) func(context.Context, time.Time) {
		rel, ok := s.matchCardTarget(root, ev.Space, ev.WorldKey, ev.Target)
		if !ok || s.d.BindRead == nil {
			return nil
		}
		const scope = domain.DefaultScopeID
		var (
			snapEpoch int64
			enabled   bool
			resetBusy bool
		)
		if err := s.d.DB.Read(ctx, func(rctx context.Context, sn store.Snapshot) error {
			snapEpoch, enabled, resetBusy = 0, false, false
			v2 := s.d.BindRead(sn)
			var err error
			if enabled, err = v2.SettingsEnabled(rctx, o); err != nil || !enabled {
				return err
			}
			if snapEpoch, err = v2.GetResetEpoch(o, scope); err != nil {
				return err
			}
			resetBusy, err = s.resetBusyAt(rctx, sn, o)
			return err
		}); err != nil {
			s.d.Log.WarnContext(ctx, "memory: snapshot epoch before card read", "owner", o, "path", rel, "err", err)
			return nil
		}
		if !enabled || resetBusy {
			return nil
		}
		startedAt := ev.StartedAt
		if startedAt.IsZero() && s.d.Clock != nil {
			startedAt = s.d.Clock.Now()
		}
		return func(fctx context.Context, fileMtime time.Time) {
			tctx, cleanup := withClockTimeout(context.WithoutCancel(fctx), s.d.Clock, beginReadFinishTimeout)
			defer cleanup()
			if err := s.d.DB.InTx(tctx, func(txCtx context.Context, tx store.Tx) error {
				r := s.d.Bind(tx)
				if err := r.V2.LockScope(o, scope); err != nil {
					return err
				}
				epoch, err := r.V2.GetResetEpoch(o, scope)
				if err != nil || epoch != snapEpoch {
					return err
				}
				if busy, err := s.resetBusy(txCtx, tx, o); err != nil || busy {
					return err
				}
				on, err := r.V2.SettingsEnabled(txCtx, o)
				if err != nil || !on {
					return err
				}
				createdAt := domain.InitCreatedAt(startedAt, fileMtime)
				return r.V2.TouchCardUsed(o, scope, rel, startedAt, createdAt)
			}); err != nil {
				s.d.Log.WarnContext(fctx, "memory: touch card last_used_at", "owner", o, "path", rel, "err", err)
			}
		}
	}
}

func (s *Service) matchCardTarget(root toolrt.PathRule, space toolrt.PathSpace, worldKey, target string) (string, bool) {
	if space != root.Space {
		return "", false
	}
	foldCase := root.Space == toolrt.PathSpaceWorld
	if foldCase && !s.matchesLocalWorld(worldKey) {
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

func withClockTimeout(ctx context.Context, clk kernel.Clock, d time.Duration) (context.Context, func()) {
	if clk == nil || d <= 0 {
		return ctx, func() {}
	}
	tctx, cancel := context.WithCancel(ctx)
	timer := clk.NewTimer(d)
	done := make(chan struct{})
	go func() {
		select {
		case <-timer.C():
			cancel()
		case <-done:
		}
	}()
	return tctx, func() {
		close(done)
		timer.Stop()
		cancel()
	}
}
