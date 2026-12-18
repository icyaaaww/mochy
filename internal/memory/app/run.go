package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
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

// EpochEnabled reports whether foreground memory injection is currently active
// for req.Owner and req's run source. When sn is non-nil it reads inside the
// caller's shared read snapshot so steady-state rounds open zero extra
// transactions.
func (s *Service) EpochEnabled(ctx context.Context, sn store.Snapshot, req inject.EpochScopeReq) (bool, error) {
	if !s.cfg.UseMemories || isMaintenanceSource(req.SourceKind, req.SourceID) {
		return false, nil
	}
	if s.d.BindRead != nil {
		if sn != nil {
			return s.d.BindRead(sn).SettingsEnabled(ctx, req.Owner)
		}
		if s.d.DB != nil {
			var on bool
			err := s.d.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
				var rerr error
				on, rerr = s.d.BindRead(sn).SettingsEnabled(ctx, req.Owner)
				return rerr
			})
			return on, err
		}
	}
	var on bool
	err := s.tx.do(ctx, func(r Repos) error {
		on = false
		st, _, err := r.Settings.Get(ctx, req.Owner)
		if err != nil {
			return err
		}
		on = st.Enabled()
		return nil
	})
	return on, err
}

// ContributeEpoch returns the L0 static memory fragment pinned into a newly
// opened ContextEpoch: global/summary.md + the summaries of the sections the
// run's agent loads + dynamically scanned Available Sections under
// Token-first budgets plus form-appropriate access guidance. Maintenance runs
// skip foreground memory injection. A chat run gets it too, with the guide the
// epoch it continues holds: the loop leaves memory out of a chat run's
// requests, and the same epoch shows it again once the branch runs as an agent.
func (s *Service) ContributeEpoch(ctx context.Context, req inject.EpochReq) ([]string, error) {
	if !s.cfg.UseMemories || isMaintenanceSource(req.SourceKind, req.SourceID) {
		return nil, nil
	}
	if !req.GateVerified {
		on, err := s.EpochEnabled(ctx, nil, inject.EpochScopeReq{
			Owner:      req.Owner,
			SourceKind: req.SourceKind,
			SourceID:   req.SourceID,
		})
		if err != nil || !on {
			return nil, err
		}
	}
	var recent domain.RecentSessions
	if slices.Contains(req.Tools, toolReadSessionName) {
		var rerr error
		recent, rerr = s.recentUncoveredSessions(ctx, req.Owner, req.Branch)
		if rerr != nil {
			s.d.Log.WarnContext(ctx, "memory: list recent uncovered sessions", "owner", req.Owner, "branch", req.Branch, "err", rerr)
		}
	}
	frag, err := s.buildEpochFragment(ctx, req.Owner, req.HasCloudSpace, !req.MemoryReadOnly, req.MemorySections, recent)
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
func (s *Service) buildEpochFragment(ctx context.Context, o kernel.OwnerID, hasCloudSpace, canWrite bool, pinned []string, recent domain.RecentSessions) (string, error) {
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
	return domain.AssembleEpochSummary(globalSummary, sections, pinned, guide, opens && listed, recent), nil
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
			info.Description = domain.SectionDescription(info.Summary, "")
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b domain.SectionInfo) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// holdsSlot reports whether run holds st's slot.
func holdsSlot(st domain.MemoryState, run kernel.RunID) bool {
	return run != "" && st.ActiveRunID == run
}

// legacyClosed is the previous release's disabled-session gate: a session it
// marked disabled stays out of automatic extraction.
func legacyClosed(th Thread) bool { return th.Mode == ModeDisabled }

// OnRunEnded reacts strictly inside tx (ZERO file I/O, ZERO nested transactions):
//   - Maintenance runs (trusted built-in preset source): verify reset_epoch,
//     commit cursor progress, clear active_run_id, reschedule next work, and
//     queue ephemeral maintenance branch cleanup.
//   - Unreadable config snapshots: release the maintenance slot and clean up if
//     e.Run matches active_run_id; otherwise skip foreground learning.
//   - Other hidden runs and manual compactions: no-op.
//   - Foreground runs: update memory_cursors (fixed-window due_at), wake
//     backoff on Succeeded, and schedule KindMaintain.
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
	return s.onMaintenanceEndedLocked(ctx, tx, repos, st, e)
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
	if firstEnable {
		if _, err := repos.V2.EnsureEnabledAt(e.Owner, scope, now); err != nil {
			return err
		}
	}
	if err := s.ensureCursorIn(ctx, tx, repos, e.Owner, scope, e.Branch); err != nil {
		return err
	}
	// Wake backoff immediately when any foreground run completes successfully.
	wokeBackoff := e.Succeeded && (prevState.FailCount > 0 || prevState.BackoffUntil != nil)
	if wokeBackoff {
		if err := repos.V2.RecordRunSuccess(e.Owner, scope, now); err != nil {
			return err
		}
	}
	// On first enable, persist a durable backfill flag and schedule Maintain
	// immediately; otherwise schedule this branch with fixed-window debounce.
	dueAt := now.Add(domain.IdleDelay)
	if firstEnable {
		if _, err := repos.V2.MarkMigrated(e.Owner, scope, pendingBackfillKey, now); err != nil {
			return err
		}
	}
	minDue, err := repos.V2.ScheduleBranchDue(e.Owner, scope, e.Branch, dueAt)
	if err != nil {
		return err
	}
	if firstEnable {
		return s.enqueueMaintainTx(ctx, tx, e.Owner, scope, prevState.ResetEpoch, now)
	}
	if wokeBackoff {
		gs, err := repos.V2.GetGardenState(e.Owner, scope)
		if err != nil {
			return err
		}
		wakeDue := earlierPtr(minDue, gs.NextDueAt)
		if wakeDue == nil {
			return nil
		}
		return s.scheduleMaintainTx(ctx, tx, e.Owner, scope, prevState.ResetEpoch, *wakeDue)
	}
	if minDue == nil {
		return nil
	}
	if !e.Succeeded && prevState.BackoffUntil != nil && prevState.BackoffUntil.After(now) {
		return s.enqueueMaintainTx(ctx, tx, e.Owner, scope, prevState.ResetEpoch, later(*minDue, *prevState.BackoffUntil))
	}
	if !minDue.After(now) {
		live, err := s.hasLiveWorkAt(ctx, tx, KindMaintain, maintainKey(e.Owner, scope))
		if err != nil || live {
			return err
		}
	}
	return s.enqueueMaintainTx(ctx, tx, e.Owner, scope, prevState.ResetEpoch, *minDue)
}

// onMaintenanceEnded settles the librarian run e inside its RunEnded Tx. Only
// the run still holding the slot under the current reset_epoch commits: a
// reset clears the slot, so an overtaken run moves no cursor. On success the
// source cursor advances to the slot's target; on failure the owner backs off.
func (s *Service) onMaintenanceEnded(ctx context.Context, tx store.Tx, e rundomain.RunEnded) error {
	const scope = domain.DefaultScopeID
	repos := s.d.Bind(tx)
	if err := repos.V2.LockScope(e.Owner, scope); err != nil {
		return err
	}
	st, _, err := repos.V2.GetState(e.Owner, scope)
	if err != nil {
		return err
	}
	return s.onMaintenanceEndedLocked(ctx, tx, repos, st, e)
}

func (s *Service) onMaintenanceEndedLocked(ctx context.Context, tx store.Tx, repos Repos, st domain.MemoryState, e rundomain.RunEnded) error {
	const scope = domain.DefaultScopeID
	now := s.d.Clock.Now()
	holder := holdsSlot(st, e.Run)
	var (
		gs       domain.GardenState
		isGarden bool
	)
	if holder {
		var err error
		gs, err = repos.V2.GetGardenState(e.Owner, scope)
		if err != nil {
			return err
		}
		isGarden = gs.ActiveRunID != "" && gs.ActiveRunID == e.Run
	}
	switch {
	case holder && e.Succeeded:
		if isGarden {
			tNow := now.UTC()
			gs.ActiveRunID = ""
			gs.BaselineRunID = e.Run
			gs.LastRunAt = &tNow
			gs.NextDueAt = nil
			gs.Failed = false
			if err := repos.V2.SaveGardenState(e.Owner, scope, gs); err != nil {
				return err
			}
		} else {
			if err := s.commitIncrement(ctx, tx, repos.V2, e, st); err != nil {
				return err
			}
		}
		if err := repos.V2.RecordRunSuccess(e.Owner, scope, now); err != nil {
			return err
		}
	case holder:
		if _, err := repos.V2.RecordRunFailure(e.Owner, scope, now.Add(domain.ComputeBackoff(st.FailCount+1)), now); err != nil {
			return err
		}
		if isGarden {
			retryGarden := now.UTC().Add(domain.GardenUrgentCooldown)
			gs.ActiveRunID = ""
			gs.Failed = true
			gs.NextDueAt = &retryGarden
			if err := repos.V2.SaveGardenState(e.Owner, scope, gs); err != nil {
				return err
			}
		}
	}
	if holder {
		if _, err := repos.V2.ReleaseActiveRun(e.Owner, scope, e.Run, now); err != nil {
			return err
		}
		if e.Succeeded && !isGarden {
			if err := adoptHandedEditsIn(repos.V2, e.Owner, scope, st); err != nil {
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
		next := earlierPtr(minDue, gs.NextDueAt)
		if !e.Succeeded {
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
		Succeeded: holder && e.Succeeded, RefreshScheduled: holder,
	}, now)
}

func hasPendingManualEdits(st domain.MemoryState, run kernel.RunID) bool {
	for _, h := range st.HandedEdits {
		if h.RunID == run {
			return true
		}
	}
	return false
}

// adoptHandedEditsIn advances the stored summary token and baseline for each
// manual edit handed to the succeeded holder run inside RunEnded's Tx (zero
// file I/O) and records an Adopted marker until KindRefresh publishes the
// replacement card-only render.
func adoptHandedEditsIn(v2 V2Repo, o kernel.OwnerID, scope string, st domain.MemoryState) error {
	if len(st.HandedEdits) == 0 {
		return nil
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
	for _, p := range slices.Sorted(maps.Keys(st.HandedEdits)) {
		h := st.HandedEdits[p]
		if h.RunID == st.ActiveRunID {
			if h.LegacyIncomplete() {
				// Incomplete N-1 multi-page or snapshot-only handoff: keep
				// baseline unchanged so the next Maintain cleanly redelivers
				// the diff, preserving any prior adopted baseline marker.
				if adoptedTok := h.EffectiveAdoptedToken(); adoptedTok != "" && adoptedTok == tokens[p] {
					nextHanded[p] = domain.HandedEdit{
						BaseToken:     adoptedTok,
						ObservedToken: adoptedTok,
						Adopted:       true,
						AdoptedToken:  adoptedTok,
					}
				}
				continue
			}
			if tokens[p] == h.BaseToken {
				tokens[p] = h.ObservedToken
				summaries[p] = h.ObservedText
				nextHanded[p] = domain.HandedEdit{
					BaseToken:     h.ObservedToken,
					ObservedToken: h.ObservedToken,
					Adopted:       true,
					AdoptedToken:  h.ObservedToken,
				}
				changed = true
			}
			continue
		}
		if h.RunID == "" && h.EffectiveAdoptedToken() != "" {
			nextHanded[p] = h
		}
	}
	if !changed {
		return nil
	}
	return v2.SaveSummaryState(o, scope, st.ResetEpoch, domain.SummaryStatePatch{
		Tokens:    tokens,
		Summaries: summaries,
		Handed:    nextHanded,
	})
}

// commitIncrement advances the slot's source cursor to its target, due again
// at once when the branch has more past it. A summary-only pass has no source.
func (s *Service) commitIncrement(ctx context.Context, tx store.Tx, v2 V2Repo, e rundomain.RunEnded, st domain.MemoryState) error {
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
	_, err := v2.AdvanceCursor(e.Owner, st.ScopeID, target.Branch, target.ToSeq, next, st.ResetEpoch)
	return err
}

// ensureCursorIn starts b's cursor inside tx when it has none: a fork inherits
// its parent's coverage up to the fork point, a branch whose physical parent
// chain or message path the previous release marked disabled anywhere starts
// closed, and a sub-agent's branch, or any branch with generate_memories off,
// is never due.
func (s *Service) ensureCursorIn(ctx context.Context, tx store.Tx, repos Repos, o kernel.OwnerID, scope string, b kernel.BranchID) error {
	return s.ensureCursorInWithCache(ctx, tx, repos, o, scope, b, nil)
}

func (s *Service) ensureCursorInWithCache(ctx context.Context, tx store.Tx, repos Repos, o kernel.OwnerID, scope string, b kernel.BranchID, treeCache map[kernel.TreeID]convdomain.TreeMap) error {
	if _, found, err := repos.V2.GetCursor(o, scope, b); err != nil || found {
		return err
	}
	var br convapp.BranchRepo
	if s.d.Conv != nil {
		br = s.d.Conv.Bind(tx, nil).Branches()
	}
	anc, err := collectBranchAncestry(ctx, br, b, treeCache)
	if err != nil {
		return err
	}
	if anc.gone {
		return nil
	}
	if _, err := repos.V2.InitForkCursor(o, scope, b, anc.parent, anc.forkAt); err != nil {
		return err
	}
	if anc.delegate || !s.cfg.GenerateMemories {
		// A sub-agent's branch is never learned from, and with generation off
		// no new session is: the cursor is read, never extracted.
		if _, err := repos.V2.MarkCursorClosed(o, scope, b); err != nil {
			return err
		}
	}
	for _, brID := range anc.ancestors {
		th, ok, err := repos.State.Thread(o, brID)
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
