package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/toolrt"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var (
	_ inject.EpochContributor   = (*Service)(nil)
	_ toolrt.PathPolicyResolver = (*Service)(nil)
)

func isMaintenanceSource(kind, id string) bool {
	return kind == string(agentdomain.RefBuiltin) && id == rundomain.MaintenancePresetID
}

// ContributeEpoch returns the L0 static memory fragment pinned into a newly
// opened ContextEpoch: global/summary.md + the summaries of the sections the
// run's agent loads + dynamically scanned Available Sections under
// Token-first budgets plus form-appropriate access guidance. Maintenance runs
// skip foreground memory injection. A chat run gets it too, with the guide the
// epoch it continues holds: the loop leaves memory out of a chat run's
// requests, and the same epoch shows it again once the branch runs as an agent.
func (s *Service) ContributeEpoch(ctx context.Context, req inject.EpochReq) ([]string, error) {
	if isMaintenanceSource(req.SourceKind, req.SourceID) {
		return nil, nil
	}
	var on bool
	if err := s.tx.do(ctx, func(r Repos) error {
		st, _, err := r.Settings.Get(ctx, req.Owner)
		on = err == nil && st.Enabled()
		return err
	}); err != nil {
		return nil, err
	}
	if !on || !s.cfg.UseMemories {
		return nil, nil
	}
	frag, err := s.buildEpochFragment(ctx, req.Owner, req.HasCloudSpace, !req.MemoryReadOnly, req.MemorySections)
	if err != nil {
		return nil, err
	}
	return []string{frag}, nil
}

// buildEpochFragment is the L0 memory block, given even to a memory with
// nothing in it yet, so a run that can write learns where memory lives from
// the first conversation on. Only such a run is told the root, the layout
// and the card format, and shown the list of sections; any other run gets
// the summaries and one sentence. Of pinned, the sections that exist load
// their summaries, read once by the scan; the others are ignored.
func (s *Service) buildEpochFragment(ctx context.Context, o kernel.OwnerID, hasCloudSpace, canWrite bool, pinned []string) (string, error) {
	globalBytes, _, err := s.d.Cloud.Read(ctx, o, domain.GlobalSummaryRelPath)
	if errors.Is(err, fs.ErrNotExist) {
		// Fall back to legacy memory_summary.md if migration has not run yet.
		globalBytes, _, err = s.d.Cloud.Read(ctx, o, domain.SummaryFile)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	globalSummary := strings.TrimSpace(string(globalBytes))
	sections, listed := s.listAvailableSections(ctx, o)
	guide, opens := domain.ForegroundAccessGuide(s.d.Cloud.LocalRoot(), hasCloudSpace, canWrite)
	return domain.AssembleEpochSummary(globalSummary, sections, pinned, guide, opens && listed), nil
}

// listAvailableSections is Sections, and false when they cannot be listed:
// the epoch then opens without the list, which would otherwise claim there
// is no section.
func (s *Service) listAvailableSections(ctx context.Context, o kernel.OwnerID) ([]domain.SectionInfo, bool) {
	out, err := s.Sections(ctx, o)
	if err != nil {
		s.d.Log.WarnContext(ctx, "memory: list sections", "owner", o, "err", err)
		return nil, false
	}
	return out, true
}

// Sections is every section of o's memory with a file under it, by name,
// with its summary when it has one. A summary that is listed but cannot be
// read fails the list: a section is never shown without a summary it has.
func (s *Service) Sections(ctx context.Context, o kernel.OwnerID) ([]domain.SectionInfo, error) {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []domain.SectionInfo
	for p := range listed {
		if !strings.HasPrefix(p, domain.SectionsPrefix) {
			continue
		}
		sec := domain.SectionOfRelPath(p)
		if sec == "" || seen[sec] {
			continue
		}
		seen[sec] = true
		info := domain.SectionInfo{Name: sec}
		summaryPath := domain.SummaryRelPathOfSection(sec)
		if _, has := listed[summaryPath]; has {
			raw, _, rerr := s.d.Cloud.Read(ctx, o, summaryPath)
			if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
				return nil, fmt.Errorf("read summary of section %q: %w", sec, rerr)
			}
			info.Summary = strings.TrimSpace(string(raw))
			info.Description = firstLineSummary(info.Summary, "")
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b domain.SectionInfo) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// ResolvePathPolicy returns the per-run toolrt.PathPolicy:
//   - All runs (foreground and maintenance): summary.md paths under the memory
//     root are declaratively denied via DenyWrite (case-folded and with a
//     single-segment wildcard for sections/*/summary.md) so summaries keep a
//     single system writer while human users edit them via UI / local editor.
//   - Maintenance runs (identified by the trusted built-in preset source)
//     additionally add a fail-closed AllowOnly jail to <mem_root>, bind
//     LocalWorld when configured (desktop), and attach a slot commit fence.
func (s *Service) ResolvePathPolicy(_ context.Context, req toolrt.PathPolicyReq) (*toolrt.PathPolicy, error) {
	root := s.memRootRule()
	deny := memoryDenyWriteRules(root)
	if !isMaintenanceSource(req.SourceKind, req.SourceID) {
		return &toolrt.PathPolicy{DenyWrite: deny}, nil
	}
	p := toolrt.AllowOnlyPaths(root)
	p.DenyWrite = deny
	p.World = s.d.LocalWorld
	p.Commit = s.slotCheck(req.Owner, req.Run)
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

// slotCheck is the commit check of a librarian run's writes: run must still
// hold its owner's maintenance slot. Reset frees the slot in the Tx that
// advances reset_epoch, so a write the reset overtook does not land. Inside a
// cloud entry's Tx the scope lock orders the check against a concurrent reset.
func (s *Service) slotCheck(o kernel.OwnerID, run kernel.RunID) func(context.Context, store.Tx, func() error) error {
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
	return func(ctx context.Context, tx store.Tx, publish func() error) error {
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

// holdsSlot reports whether run holds st's slot.
func holdsSlot(st domain.MemoryState, run kernel.RunID) bool {
	return run != "" && st.ActiveRunID == run
}

// legacyClosed is the previous release's disabled-session gate: a session it
// marked disabled stays out of automatic extraction.
func legacyClosed(th Thread) bool { return th.Mode == ModeDisabled }

func (s *Service) memRootRule() toolrt.PathRule {
	if local := s.d.Cloud.LocalRoot(); local != "" {
		return toolrt.PathRule{Space: toolrt.PathSpaceWorld, Prefix: local}
	}
	return toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: domain.CloudRoot}
}

// OnRunEnded reacts strictly inside tx (ZERO file I/O, ZERO nested transactions):
//   - Maintenance runs (trusted built-in preset source): verify reset_epoch,
//     commit cursor progress, clear active_run_id, reschedule next work, and
//     queue ephemeral maintenance branch cleanup.
//   - Unreadable config snapshots: release the maintenance slot and clean up if
//     e.Run matches active_run_id; otherwise skip foreground learning.
//   - Other hidden runs and manual compactions: no-op.
//   - Foreground runs: update memory_cursors (due_at + last_run_model), wake
//     backoff on Succeeded, schedule KindMaintain, and enqueue KindPostRun.
func (s *Service) OnRunEnded(ctx context.Context, tx store.Tx, e rundomain.RunEnded) error {
	if e.ConfigUnreadable {
		return s.onUnreadableRunEnded(ctx, tx, e)
	}
	if isMaintenanceSource(string(e.Source.Kind), string(e.Source.ID)) {
		return s.onMaintenanceEnded(ctx, tx, e)
	}
	if e.Hidden || e.Kind == rundomain.KindCompact {
		return nil
	}
	return s.onForegroundEnded(ctx, tx, e)
}

func (s *Service) onUnreadableRunEnded(ctx context.Context, tx store.Tx, e rundomain.RunEnded) error {
	const scope = domain.DefaultScopeID
	repos := s.d.Bind(tx)
	if err := repos.V2.LockScope(e.Owner, scope); err != nil {
		return err
	}
	st, _, err := repos.V2.GetState(e.Owner, scope)
	if err != nil {
		return err
	}
	if !holdsSlot(st, e.Run) {
		return nil
	}
	e.Succeeded = false
	return s.onMaintenanceEndedLocked(ctx, tx, repos, st, e, "")
}

func (s *Service) onForegroundEnded(ctx context.Context, tx store.Tx, e rundomain.RunEnded) error {
	if e.Kind == rundomain.KindDelegated {
		return nil
	}
	const scope = domain.DefaultScopeID
	repos := s.d.Bind(tx)
	st, _, err := repos.Settings.Get(ctx, e.Owner)
	if err != nil {
		return err
	}
	now := s.d.Clock.Now()
	if !st.Enabled() {
		return nil
	}
	if err := repos.V2.LockScope(e.Owner, scope); err != nil {
		return err
	}
	prevState, found, err := repos.V2.GetState(e.Owner, scope)
	if err != nil {
		return err
	}
	firstEnable := !found || prevState.EnabledAt == nil
	if _, err := repos.V2.EnsureEnabledAt(e.Owner, scope, now); err != nil {
		return err
	}
	if err := s.ensureCursorIn(ctx, tx, repos, e.Owner, scope, e.Branch); err != nil {
		return err
	}
	// Wake backoff immediately when any foreground run completes successfully.
	if e.Succeeded && (prevState.FailCount > 0 || prevState.BackoffUntil != nil) {
		if err := repos.V2.RecordRunSuccess(e.Owner, scope, now); err != nil {
			return err
		}
	}
	// The longest idle wait until PostRun has measured the increment.
	minDue, err := repos.V2.ScheduleBranchDue(e.Owner, scope, e.Branch, now.Add(domain.ShortChatIdleDelay), e.Model)
	if err != nil {
		return err
	}
	if minDue != nil {
		if err := s.scheduleMaintainTx(ctx, tx, e.Owner, scope, prevState.ResetEpoch, *minDue); err != nil {
			return err
		}
	}
	return s.enqueue(ctx, tx, KindPostRun, workdomain.DedupeKey(e.Run), Task{
		Owner:       e.Owner,
		ScopeID:     scope,
		Epoch:       prevState.ResetEpoch,
		Branch:      e.Branch,
		Run:         e.Run,
		Model:       e.Model,
		Succeeded:   e.Succeeded,
		FirstEnable: firstEnable,
	}, now)
}

// onMaintenanceEnded settles the librarian run e inside its RunEnded Tx. Only
// the run still holding the slot under the current reset_epoch commits: a
// reset clears the slot, so an overtaken run moves no cursor. On success the
// source cursor advances to the slot's target and the run's final reply
// becomes that branch's episode; on failure the owner backs off.
func (s *Service) onMaintenanceEnded(ctx context.Context, tx store.Tx, e rundomain.RunEnded) error {
	const scope = domain.DefaultScopeID
	repos := s.d.Bind(tx)
	// When a succeeded maintenance run targets a source branch, acquire the
	// source branch row lock BEFORE memory_state (LockScope) so UpsertEpisodeIn
	// follows the exact same conv_branches -> memory_state lock order as
	// foreground EndRun on PostgreSQL.
	var lockedBranch kernel.BranchID
	if e.Succeeded && s.d.Conv != nil {
		preSt, _, err := repos.V2.GetState(e.Owner, scope)
		if err != nil {
			return err
		}
		if holdsSlot(preSt, e.Run) && preSt.Active.Branch != "" && preSt.Active.ToSeq > 0 {
			if err := s.d.Conv.Bind(tx, nil).Branches().LockBranch(ctx, preSt.Active.Branch); err != nil {
				return err
			}
			lockedBranch = preSt.Active.Branch
		}
	}
	if err := repos.V2.LockScope(e.Owner, scope); err != nil {
		return err
	}
	st, _, err := repos.V2.GetState(e.Owner, scope)
	if err != nil {
		return err
	}
	return s.onMaintenanceEndedLocked(ctx, tx, repos, st, e, lockedBranch)
}

func (s *Service) onMaintenanceEndedLocked(ctx context.Context, tx store.Tx, repos Repos, st domain.MemoryState, e rundomain.RunEnded, lockedBranch kernel.BranchID) error {
	const scope = domain.DefaultScopeID
	now := s.d.Clock.Now()
	holder := holdsSlot(st, e.Run)
	switch {
	case holder && e.Succeeded:
		if err := s.commitIncrement(ctx, tx, repos.V2, e, st, lockedBranch); err != nil {
			return err
		}
		if err := repos.V2.RecordRunSuccess(e.Owner, scope, now); err != nil {
			return err
		}
	case holder:
		if _, err := repos.V2.RecordRunFailure(e.Owner, scope, now.Add(domain.ComputeBackoff(st.FailCount+1)), now); err != nil {
			return err
		}
	}
	if holder {
		if _, err := repos.V2.ReleaseActiveRun(e.Owner, scope, e.Run, now); err != nil {
			return err
		}
		var morePages bool
		if e.Succeeded {
			var err error
			if morePages, err = adoptHandedEditsIn(repos.V2, e.Owner, scope, st); err != nil {
				return err
			}
		}
		if err := s.scheduleRefreshTx(ctx, tx, e.Owner, scope, st.ResetEpoch, now); err != nil {
			return err
		}
		minDue, err := repos.V2.MinDueAt(e.Owner, scope)
		if err != nil {
			return err
		}
		var next *time.Time
		if minDue != nil {
			t := *minDue
			next = &t
		}
		if e.Succeeded {
			if morePages && (next == nil || now.Before(*next)) {
				t := now
				next = &t
			}
		} else {
			backoffAt := now.Add(domain.ComputeBackoff(st.FailCount + 1))
			if next != nil {
				t := later(*next, backoffAt)
				next = &t
			} else if hasPendingManualEdits(st, e.Run) {
				next = &backoffAt
			}
		}
		if next != nil {
			if err := s.scheduleMaintainTx(ctx, tx, e.Owner, scope, st.ResetEpoch, *next); err != nil {
				return err
			}
		}
	}
	return s.enqueue(ctx, tx, KindCleanup, workdomain.DedupeKey(e.Run), Task{
		Owner: e.Owner, ScopeID: scope, Epoch: st.ResetEpoch, Branch: e.Branch, Run: e.Run,
		Succeeded: holder && e.Succeeded,
	}, now)
}

func hasPendingManualEdits(st domain.MemoryState, run kernel.RunID) bool {
	for _, h := range st.HandedEdits {
		if !h.Adopted && (h.RunID == run || (h.TotalBytes > 0 && h.DeliveredBytes < h.TotalBytes)) {
			return true
		}
	}
	return false
}

// adoptHandedEditsIn promotes PendingDeliveredBytes -> DeliveredBytes for each
// handed owner edit on the succeeded holder run inside RunEnded's Tx (zero file
// I/O). Once full delivery is proved (Complete), it advances the stored summary
// token and baseline (inline ObservedText, or empty text + AdoptedRef for >256
// KiB summaries) and records an Adopted marker until KindRefresh publishes the
// replacement card-only render. Returns morePages=true when at least one manual
// edit still has undelivered bytes so KindMaintain is scheduled immediately.
func adoptHandedEditsIn(v2 V2Repo, o kernel.OwnerID, scope string, st domain.MemoryState) (bool, error) {
	if len(st.HandedEdits) == 0 {
		return false, nil
	}
	tokens := maps.Clone(st.LastTokens)
	if tokens == nil {
		tokens = map[string]string{}
	}
	summaries := maps.Clone(st.LastGeneratedSummaries)
	if summaries == nil {
		summaries = map[string]string{}
	}
	nextHanded := make(map[string]domain.HandedEdit, len(st.HandedEdits))
	changed := false
	morePages := false
	for _, p := range slices.Sorted(maps.Keys(st.HandedEdits)) {
		h := st.HandedEdits[p]
		wasActive := h.RunID == st.ActiveRunID
		if wasActive {
			h.RunID = ""
		}
		if !h.Adopted && wasActive && tokens[p] == h.BaseToken {
			if h.PendingDeliveredBytes > h.DeliveredBytes {
				h.DeliveredBytes = h.PendingDeliveredBytes
				changed = true
			}
			h.PendingDeliveredBytes = 0
			if h.Complete() {
				tokens[p] = h.ObservedToken
				if h.ObservedRef != "" {
					if h.ObservedPrefix != "" {
						summaries[p] = h.ObservedPrefix
					} else {
						summaries[p] = domain.AdoptedRefBaselineMarker
					}
				} else {
					summaries[p] = h.ObservedText
				}
				retired := append([]string(nil), h.RetiredRefs...)
				if old := h.EffectiveAdoptedRef(); old != "" && old != h.ObservedRef && !slices.Contains(retired, old) {
					retired = append(retired, old)
				}
				if h.RevertFromRef != "" && h.RevertFromRef != h.ObservedRef && !slices.Contains(retired, h.RevertFromRef) {
					retired = append(retired, h.RevertFromRef)
				}
				nextHanded[p] = domain.HandedEdit{
					ObservedToken: h.ObservedToken,
					Adopted:       true,
					AdoptedToken:  h.ObservedToken,
					AdoptedRef:    h.ObservedRef,
					RetiredRefs:   retired,
				}
				changed = true
				continue
			}
			if h.TotalBytes > 0 && h.DeliveredBytes < h.TotalBytes {
				morePages = true
			}
		} else {
			h.PendingDeliveredBytes = 0
			if !h.Adopted && h.TotalBytes > 0 && h.DeliveredBytes < h.TotalBytes {
				morePages = true
			}
		}
		nextHanded[p] = h
	}
	if !changed {
		return morePages, nil
	}
	return morePages, v2.AdoptHandedEdits(o, scope, st.ResetEpoch, tokens, summaries, nextHanded)
}

// commitIncrement advances the slot's source cursor to its target, due again
// at once when the branch has more past it, and stores the run's final reply
// as the source branch's episode. A summary-only pass has no source.
func (s *Service) commitIncrement(ctx context.Context, tx store.Tx, v2 V2Repo, e rundomain.RunEnded, st domain.MemoryState, lockedBranch kernel.BranchID) error {
	target := st.Active
	if target.Branch == "" || target.ToSeq <= 0 {
		return nil
	}
	var next *time.Time
	if s.d.Conv != nil {
		v, err := s.d.Conv.Bind(tx, nil).Branches().ReadView(ctx, target.Branch)
		if err != nil && !isGone(err) {
			return err
		}
		if err == nil && v.Head > target.ToSeq {
			now := s.d.Clock.Now()
			next = &now
		}
	}
	if _, err := v2.AdvanceCursor(e.Owner, st.ScopeID, target.Branch, target.ToSeq, next, st.ResetEpoch); err != nil {
		return err
	}
	if s.d.Conv == nil || lockedBranch != target.Branch {
		return nil
	}
	reply, err := s.finalReplyIn(ctx, tx, e.Owner, e.Branch)
	if err != nil || reply == "" {
		return err
	}
	err = s.d.Conv.UpsertEpisodeIn(ctx, tx, convdomain.BranchEpisode{
		BranchID: target.Branch, CoveredUpToSeq: target.ToSeq,
		SummaryText: domain.TruncateTokens(reply, domain.EpisodeMaxTokens), UpdatedAt: s.d.Clock.Now(),
	})
	if errors.Is(err, convdomain.ErrBranchDeleted) {
		return nil
	}
	return err
}

// finalReplyIn is the text of the last assistant message on the librarian's
// branch b, read inside tx.
func (s *Service) finalReplyIn(ctx context.Context, tx store.Tx, o kernel.OwnerID, b kernel.BranchID) (string, error) {
	sl, err := s.d.Conv.ReadPhysicalRangeIn(ctx, tx, o, b, 2, toHead)
	if err != nil {
		return "", err
	}
	for i := len(sl.Entries) - 1; i >= 0; i-- {
		n, ok := sl.Entries[i].Entry.(wire.Node)
		if !ok || n.Superseded || n.Role != wire.RoleAssistant {
			continue
		}
		var parts []string
		for _, p := range n.Parts {
			if t, ok := p.(wire.Text); ok && strings.TrimSpace(t.Text) != "" {
				parts = append(parts, t.Text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n")), nil
	}
	return "", nil
}

// ensureCursorIn starts b's cursor inside tx when it has none: a fork inherits
// its parent's coverage up to the fork point, a branch whose fork path the
// previous release marked disabled anywhere starts closed, and a sub-agent's
// branch, or any branch with generate_memories off, is never due.
func (s *Service) ensureCursorIn(ctx context.Context, tx store.Tx, repos Repos, o kernel.OwnerID, scope string, b kernel.BranchID) error {
	if _, found, err := repos.V2.GetCursor(o, scope, b); err != nil || found {
		return err
	}
	var (
		parent   kernel.BranchID
		forkAt   kernel.Seq
		delegate bool
		path     = []kernel.BranchID{b}
	)
	if s.d.Conv != nil {
		v, err := s.d.Conv.Bind(tx, nil).Branches().ReadView(ctx, b)
		if isGone(err) {
			return nil
		}
		if err != nil {
			return err
		}
		delegate = v.Kind == wire.BranchDelegate
		if len(v.Path) >= 2 {
			parent, forkAt = v.Path[len(v.Path)-2].Branch, v.Path[len(v.Path)-2].UpTo
		}
		for _, seg := range v.Path {
			if seg.Branch != b {
				path = append(path, seg.Branch)
			}
		}
	}
	if _, err := repos.V2.InitForkCursor(o, scope, b, parent, forkAt); err != nil {
		return err
	}
	if delegate || !s.cfg.GenerateMemories {
		// A sub-agent's branch is never learned from, and with generation off
		// no new session is: the cursor is read, never extracted.
		if _, err := repos.V2.MarkCursorClosed(o, scope, b); err != nil {
			return err
		}
	}
	for _, br := range path {
		th, ok, err := repos.State.Thread(o, br)
		if err != nil {
			return err
		}
		if ok && legacyClosed(th) {
			_, err = repos.V2.MarkCursorClosed(o, scope, b)
			return err
		}
	}
	return nil
}
