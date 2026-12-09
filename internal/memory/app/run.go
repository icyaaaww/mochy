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
	_ inject.Contributor        = (*Service)(nil)
	_ toolrt.PathPolicyResolver = (*Service)(nil)
)

// ContributeEpoch returns the L0 static memory fragment pinned into a newly
// opened ContextEpoch: global/summary.md + the summaries of the sections the
// run's agent loads + dynamically scanned Available Sections under
// Token-first budgets (<= 4,000 tokens and <= 200 lines) plus
// form-appropriate access guidance. A chat run gets it too, with the guide
// the epoch it continues holds: the loop leaves memory out of a chat run's
// requests, and the same epoch shows it again once the branch runs as an
// agent.
func (s *Service) ContributeEpoch(ctx context.Context, req inject.EpochReq) ([]string, error) {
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

// Contribute provides optional L1 VectorIndex pre-recall as a persisted
// RoleInjection Delta node, deduplicated per Epoch and capped at <= 400 tokens.
// Returns nil when VectorPreRecall is disabled, the owner's memory is off or
// the run is a chat, which reads no memory.
func (s *Service) Contribute(ctx context.Context, req inject.Req) ([]wire.Node, error) {
	if !s.cfg.VectorPreRecall || !s.cfg.UseMemories || req.Mode == wire.ModeChat {
		return nil, nil
	}
	var on bool
	if err := s.tx.do(ctx, func(r Repos) error {
		on = false
		st, _, err := r.Settings.Get(ctx, req.Owner)
		if err != nil {
			return err
		}
		on = st.Enabled()
		return nil
	}); err != nil || !on {
		return nil, err
	}
	queryText := latestUserText(req.Entries)
	if queryText == "" {
		return nil, nil
	}
	hits, err := s.d.Vectors.Search(ctx, domain.VectorQuery{
		Owner:     req.Owner,
		ScopeID:   domain.DefaultScopeID,
		QueryText: queryText,
		TopK:      domain.PreRecallMaxHits * 2,
		MinScore:  0.15,
	})
	if err != nil || len(hits) == 0 {
		return nil, err
	}
	already := recalledInCurrentEpoch(req.Entries)
	var chosen []domain.CardEntry
	for _, h := range hits {
		// An index built before a path stopped being a card, as under a
		// reserved section name, may still hold it.
		if already[h.RelPath] || !domain.IsCardRelPath(h.RelPath) {
			continue
		}
		raw, _, err := s.d.Cloud.Read(ctx, req.Owner, h.RelPath)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		card, err := domain.ParseCard(raw)
		if err != nil {
			s.d.Log.WarnContext(ctx, "memory: skip invalid recalled card", "owner", req.Owner, "path", h.RelPath, "err", err)
			continue
		}
		chosen = append(chosen, domain.CardEntry{RelPath: h.RelPath, Card: card})
		if len(chosen) >= domain.PreRecallMaxHits {
			break
		}
	}
	text := domain.FormatPreRecall(chosen, domain.PreRecallMaxTokens)
	if text == "" {
		return nil, nil
	}
	return []wire.Node{{
		Role:  wire.RoleInjection,
		Parts: wire.Parts{wire.Text{Text: text}},
	}}, nil
}

func latestUserText(entries []wire.PathEntry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		n, ok := entries[i].Entry.(wire.Node)
		if !ok || n.Superseded || n.Role != wire.RoleUser || wire.IsNotice(n.Display) {
			continue
		}
		var parts []string
		for _, p := range n.Parts {
			if t, ok := p.(wire.Text); ok && strings.TrimSpace(t.Text) != "" {
				parts = append(parts, t.Text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

func recalledInCurrentEpoch(entries []wire.PathEntry) map[string]bool {
	seen := map[string]bool{}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i].Entry
		n, isNode := e.(wire.Node)
		if isNode && n.Superseded {
			continue
		}
		if _, ok := wire.ContextEpochOf(e); ok {
			break
		}
		if !isNode || n.Role != wire.RoleInjection {
			continue
		}
		for _, p := range n.Parts {
			if t, ok := p.(wire.Text); ok {
				for _, rel := range domain.ParseRecalledPaths(t.Text) {
					seen[rel] = true
				}
			}
		}
	}
	return seen
}

// ResolvePathPolicy returns the per-run toolrt.PathPolicy:
//   - All runs (foreground and maintenance): summary.md paths are read-only so
//     summaries have a single system writer (human users still edit summary.md
//     directly via UI / local editor), and card writes under <mem_root>/*/cards/*.md
//     pass zero-I/O domain.ValidateCardStrict.
//   - KindMemoryMaintenance additionally adds a fail-closed AllowOnly jail to
//     <mem_root> and a slot commit fence.
func (s *Service) ResolvePathPolicy(_ context.Context, req toolrt.PathPolicyReq) (*toolrt.PathPolicy, error) {
	root := s.memRootRule()
	check := s.memoryWriteCheck(root)
	if req.RunKind != string(rundomain.KindMemoryMaintenance) {
		return &toolrt.PathPolicy{WriteCheck: check}, nil
	}
	p := toolrt.AllowOnlyPaths(root)
	p.WriteCheck = check
	p.Commit = s.slotCheck(req.Owner, req.Run)
	return p, nil
}

// memoryWriteCheck normalizes target under root case-insensitively once:
// it refuses agent writes to summary.md paths, and when data is non-nil it
// enforces domain.ValidateCardStrict on card files (*/cards/*.md). Non-card
// and non-memory paths pass through untouched.
func (s *Service) memoryWriteCheck(root toolrt.PathRule) func(context.Context, toolrt.PathSpace, string, []byte) error {
	lowerPrefix := strings.ToLower(root.Prefix)
	return func(_ context.Context, space toolrt.PathSpace, target string, data []byte) error {
		if space != root.Space {
			return nil
		}
		lowerRel, ok := toolrt.RelUnderRoot(space, strings.ToLower(target), lowerPrefix)
		if !ok {
			return nil
		}
		if isProtectedSummaryRelPath(lowerRel) {
			return fmt.Errorf("%w: %q is read-only under run policy", toolrt.ErrPathDenied, target)
		}
		if data != nil && domain.IsCardRelPath(lowerRel) {
			if err := domain.ValidateCardStrict(data); err != nil {
				return fmt.Errorf("%w: invalid memory card %q: %w", toolrt.ErrPathDenied, lowerRel, err)
			}
		}
		return nil
	}
}

func isProtectedSummaryRelPath(lowerRel string) bool {
	if lowerRel == domain.GlobalSummaryRelPath || lowerRel == domain.LegacyGlobalPrefix+domain.V2SummaryFilename {
		return true
	}
	if rest, ok := strings.CutPrefix(lowerRel, domain.SectionsPrefix); ok {
		sec, file, hasSlash := strings.Cut(rest, "/")
		return hasSlash && sec != "" && file == domain.V2SummaryFilename
	}
	return false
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

// OnRunEnded reacts strictly inside tx (ZERO file I/O, ZERO nested transactions).
// It switches on e.Kind:
//   - KindMemoryMaintenance: verifies reset_epoch, commits cursor progress and
//     branch_episodes, clears active_run_id, reschedules next work, and queues
//     ephemeral maintenance branch cleanup.
//   - Foreground runs: updates dual-segment memory_cursors (due_at + last_run_model),
//     wakes backoff on Succeeded, schedules KindMaintain via RescheduleTx, and
//     enqueues async KindPostRun for heat stats, explicit card routing refresh,
//     and ΔL due refinement.
func (s *Service) OnRunEnded(ctx context.Context, tx store.Tx, e rundomain.RunEnded) error {
	if e.Kind == rundomain.KindMemoryMaintenance {
		return s.onMaintenanceEnded(ctx, tx, e)
	}
	if e.Kind == rundomain.KindCompact {
		return nil
	}
	return s.onForegroundEnded(ctx, tx, e)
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
	now := s.d.Clock.Now()
	if err := repos.V2.LockScope(e.Owner, scope); err != nil {
		return err
	}
	st, _, err := repos.V2.GetState(e.Owner, scope)
	if err != nil {
		return err
	}
	holder := holdsSlot(st, e.Run)
	switch {
	case holder && e.Succeeded:
		if err := s.commitIncrement(ctx, tx, repos.V2, e, st); err != nil {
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
		if e.Succeeded {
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
		if minDue != nil {
			next := *minDue
			if !e.Succeeded {
				next = later(next, now.Add(domain.ComputeBackoff(st.FailCount+1)))
			}
			if err := s.scheduleMaintainTx(ctx, tx, e.Owner, scope, st.ResetEpoch, next); err != nil {
				return err
			}
		}
	}
	return s.enqueue(ctx, tx, KindCleanup, workdomain.DedupeKey(e.Run), Task{
		Owner: e.Owner, ScopeID: scope, Epoch: st.ResetEpoch, Branch: e.Branch, Run: e.Run,
		Succeeded: holder && e.Succeeded,
	}, now)
}

// adoptHandedEditsIn advances the stored summary token and exact handed text
// baseline inside RunEnded's Tx (zero file I/O) for each handed owner edit
// whose run ID, baseline token, and full-delivery proof (Complete) still match
// the state observed at handoff time, and records Adopted markers until
// KindRefresh publishes the new card-only render. Unfinished or legacy
// unproved entries are preserved (with RunID cleared) so progress is never
// silently truncated or dropped.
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
	nextHanded := map[string]domain.HandedEdit{}
	for p, h := range st.HandedEdits {
		if h.RunID == st.ActiveRunID {
			h.RunID = ""
		}
		nextHanded[p] = h
	}
	changed := false
	for _, p := range slices.Sorted(maps.Keys(st.HandedEdits)) {
		h := st.HandedEdits[p]
		if h.Adopted || h.RunID != st.ActiveRunID || tokens[p] != h.BaseToken || !h.Complete() || h.ObservedRef != "" {
			continue
		}
		tokens[p] = h.ObservedToken
		summaries[p] = h.ObservedText
		nextHanded[p] = domain.HandedEdit{
			ObservedToken: h.ObservedToken,
			Adopted:       true,
			AdoptedToken:  h.ObservedToken,
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return v2.AdoptHandedEdits(o, scope, st.ResetEpoch, tokens, summaries, nextHanded)
}

// commitIncrement advances the slot's source cursor to its target, due again
// at once when the branch has more past it, and stores the run's final reply
// as the source branch's episode. A summary-only pass has no source.
func (s *Service) commitIncrement(ctx context.Context, tx store.Tx, v2 V2Repo, e rundomain.RunEnded, st domain.MemoryState) error {
	target := st.Active
	if target.Branch == "" || target.ToSeq <= 0 {
		return nil
	}
	var next *time.Time
	if s.d.Conv != nil {
		v, err := s.d.Conv.Bind(tx, nil).Branches().WriteView(ctx, target.Branch)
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
	if s.d.Conv == nil {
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
		v, err := s.d.Conv.Bind(tx, nil).Branches().WriteView(ctx, b)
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
