package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var (
	succeededOutcome = workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}
	invalidOutcome   = workdomain.Outcome{Kind: workdomain.OutcomeFailed, Class: "invalid"}
)

// failed logs err and fails the work attempt with it, retryably unless the
// store rejected it.
func (s *Service) failed(ctx context.Context, err error) workdomain.Outcome {
	s.d.Log.WarnContext(ctx, "memory: work attempt failed", "err", err)
	return workapp.Fail(err, nil)
}

// toHead reads a branch through its head.
const toHead = kernel.Seq(math.MaxInt64)

// pageEntries is how many log entries one read of a source branch takes.
const pageEntries = 64

// Maintain is the single-owner background maintenance work handler
// (KindMaintain). memory_state.active_run_id enforces real concurrency = 1.
func (s *Service) Maintain(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalidOutcome
	}
	var (
		enabled bool
		chosen  string
		st      domain.MemoryState
	)
	if err := s.tx.do(ctx, func(r Repos) error {
		set, _, err := r.Settings.Get(ctx, t.Owner)
		if err != nil {
			return err
		}
		enabled, chosen = set.Enabled(), set.Model()
		st, _, err = r.V2.GetState(t.Owner, t.ScopeID)
		return err
	}); err != nil {
		return s.failed(ctx, err)
	}
	if !enabled {
		return succeededOutcome
	}
	now := s.d.Clock.Now()
	if st.ActiveRunID != "" {
		alive, err := s.runAlive(ctx, st.ActiveRunID)
		if err != nil {
			return s.failed(ctx, err)
		}
		if alive {
			return succeededOutcome
		}
		// The holder ended without its RunEnded reaching memory, or was never
		// admitted: free the slot and keep its cursor where it was.
		if err := s.tx.do(ctx, func(r Repos) error {
			_, err := r.V2.ReleaseActiveRun(t.Owner, t.ScopeID, st.ActiveRunID, now)
			return err
		}); err != nil {
			return s.failed(ctx, err)
		}
	}
	// Respect failure backoff, probing at least once per ProbePeriod.
	if st.BackoffUntil != nil && now.Before(*st.BackoffUntil) {
		return s.retryAt(ctx, t, st.ResetEpoch, earlier(*st.BackoffUntil, now.Add(domain.ProbePeriod)))
	}
	// The owner's foreground conversation goes first.
	busy, err := s.foregroundBusy(ctx, t.Owner)
	if err != nil {
		return s.failed(ctx, err)
	}
	if busy {
		return s.retryAt(ctx, t, st.ResetEpoch, now.Add(domain.ForegroundYield))
	}

	if err := s.settleGlobalDir(ctx, t.Owner, t.ScopeID, st.ResetEpoch); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	if err := s.MigrateLegacy(ctx, t.Owner, t.ScopeID, st.ResetEpoch); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
		s.d.Log.WarnContext(ctx, "memory: legacy migration failed", "owner", t.Owner, "err", err)
	}
	explicitDiffs, err := s.AbsorbManualEdits(ctx, t.Owner, t.ScopeID, st.ResetEpoch)
	if errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	}
	if err != nil {
		return s.failed(ctx, err)
	}

	oldestFirst := domain.PickBatchOrder(s.batchSeq.Add(1))
	var due []domain.Cursor
	if err := s.tx.do(ctx, func(r Repos) (err error) {
		due, err = r.V2.ListDueCursors(t.Owner, t.ScopeID, now, oldestFirst, 8)
		return err
	}); err != nil {
		return s.failed(ctx, err)
	}
	if chosen, err = s.chosenModel(ctx, t.Owner, chosen); err != nil {
		return s.failed(ctx, err)
	}
	var (
		plan    *slicePlan
		model   string
		waiting bool
	)
	for _, c := range due {
		m, skip, err := s.extractionModel(ctx, t.Owner, chosen, c.LastRunModel, st.LastToolModel)
		if err != nil {
			return s.failed(ctx, err)
		}
		if m == "" && !skip {
			// No text model can read this range yet: it waits, due, until one
			// is configured or the owner chats with one.
			waiting = true
			continue
		}
		p, alive, err := s.buildSandwichSlice(ctx, t.Owner, c, m, len(due))
		if err != nil {
			return s.failed(ctx, err)
		}
		if !alive {
			if err := s.tx.do(ctx, func(r Repos) error {
				_, err := r.V2.MarkCursorClosed(t.Owner, t.ScopeID, c.BranchID)
				return err
			}); err != nil {
				return s.failed(ctx, err)
			}
			continue
		}
		if skip || p.to <= c.BranchUpToSeq || p.text == "" {
			// Nothing new past the cursor, nothing in it to read, or a range its
			// own model (one that writes no text) produced: settle it without
			// extraction.
			settleTo := p.to
			if skip {
				settleTo = p.head
			}
			if err := s.tx.do(ctx, func(r Repos) error {
				_, err := r.V2.AdvanceCursor(t.Owner, t.ScopeID, c.BranchID, settleTo, nil, st.ResetEpoch)
				return err
			}); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
				return s.failed(ctx, err)
			}
			continue
		}
		plan, model = &p, m
		break
	}
	if plan == nil && len(explicitDiffs) > 0 {
		if model, err = s.consolidationModel(ctx, t.Owner, chosen, st.LastToolModel); err != nil {
			return s.failed(ctx, err)
		}
	}
	if model == "" {
		return s.rescheduleRest(ctx, t, st.ResetEpoch, waiting)
	}
	prompt := s.buildMaintenancePrompt(ctx, t.Owner, plan, explicitDiffs)
	if err := s.dispatchLibrarian(ctx, t.Owner, t.ScopeID, st.ResetEpoch, model, plan, prompt); err != nil {
		if errors.Is(err, domain.ErrEpochMismatch) {
			return succeededOutcome
		}
		return s.failed(ctx, err)
	}
	return succeededOutcome
}

// retryAt sets the owner's maintain item to at.
func (s *Service) retryAt(ctx context.Context, t Task, epoch int64, at time.Time) workdomain.Outcome {
	if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return s.scheduleMaintainTx(ctx, tx, t.Owner, t.ScopeID, epoch, at)
	}); err != nil {
		return s.failed(ctx, err)
	}
	return succeededOutcome
}

// rescheduleRest sets the maintain item to the next due cursor, if any; while
// a due cursor waits for a model, no sooner than a probe period from now.
func (s *Service) rescheduleRest(ctx context.Context, t Task, epoch int64, waiting bool) workdomain.Outcome {
	if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		minDue, err := s.d.Bind(tx).V2.MinDueAt(t.Owner, t.ScopeID)
		if err != nil || minDue == nil {
			return err
		}
		at := *minDue
		if waiting {
			// Retried after a probe period, not in a hot loop.
			at = later(at, s.d.Clock.Now().Add(domain.ProbePeriod))
		}
		return s.scheduleMaintainTx(ctx, tx, t.Owner, t.ScopeID, epoch, at)
	}); err != nil {
		return s.failed(ctx, err)
	}
	return succeededOutcome
}

// chosenModel is the memory model in force: the one the owner chose, else the
// deployment's default, whichever first writes text; a choice the catalog no
// longer has, or an image model, is passed over rather than run and failed.
func (s *Service) chosenModel(ctx context.Context, o kernel.OwnerID, owners string) (string, error) {
	for _, m := range []string{owners, s.cfg.DefaultMemoryModel()} {
		ok, err := s.isTextToolModel(ctx, o, m)
		if err != nil || ok {
			return m, err
		}
	}
	return "", nil
}

// extractionModel picks the model that extracts a range: the memory model
// in force; else the range's own model when it writes text; else the last
// text model the owner used. A range is skipped only when its own model
// writes no text (an image model) and the owner has used no text model:
// the range may still hold text turns from before its last run.
func (s *Service) extractionModel(ctx context.Context, o kernel.OwnerID, chosen, lastRunModel, lastToolModel string) (model string, skip bool, err error) {
	if chosen != "" {
		return chosen, false, nil
	}
	switch fit, err := s.fitOf(ctx, o, lastRunModel); {
	case err != nil:
		return "", false, err
	case fit == modelText:
		return lastRunModel, false, nil
	case fit == modelNoText:
		m, err := s.consolidationModel(ctx, o, "", lastToolModel)
		return m, m == "" && err == nil, err
	}
	m, err := s.consolidationModel(ctx, o, "", lastToolModel)
	return m, false, err
}

// consolidationModel is the chosen memory model, else the last text model
// the owner used, else none: maintenance then waits.
func (s *Service) consolidationModel(ctx context.Context, o kernel.OwnerID, chosen, lastToolModel string) (string, error) {
	if chosen != "" {
		return chosen, nil
	}
	ok, err := s.isTextToolModel(ctx, o, lastToolModel)
	if err != nil || !ok {
		return "", err
	}
	return lastToolModel, nil
}

// runAlive reports whether run has not ended. A run the store does not know
// (or a slot still pending its admission) is not alive; any other error is
// returned, so a passing outage never frees a live run's slot.
func (s *Service) runAlive(ctx context.Context, run kernel.RunID) (bool, error) {
	if s.d.Runs == nil {
		return false, nil
	}
	rec, err := s.d.Runs.Get(ctx, run)
	if errors.Is(err, rundomain.ErrRunNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !rec.Ended(), nil
}

// foregroundBusy reports whether one of the owner's own runs is going.
func (s *Service) foregroundBusy(ctx context.Context, o kernel.OwnerID) (bool, error) {
	if s.d.Runs == nil {
		return false, nil
	}
	rs, err := s.d.Runs.ListActive(ctx, o)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rs, func(r rundomain.Record) bool { return r.Kind != rundomain.KindMemoryMaintenance }), nil
}

// slicePlan is one branch's sandwich input for a librarian pass: the prior
// episode, a few entries before the cursor as context, and the new entries
// [from, to] that fit the slice budget. head is the branch's head when read.
type slicePlan struct {
	tree     kernel.TreeID
	branch   kernel.BranchID
	from, to kernel.Seq
	head     kernel.Seq
	episode  string
	overlap  string
	text     string
}

// buildSandwichSlice plans c's next increment, reading the branch page by
// page only as far as the budget needs. alive is false when the source branch
// is gone. The plan's to is the last entry that fit, so what did not fit stays
// past the cursor for the next pass instead of being skipped.
func (s *Service) buildSandwichSlice(ctx context.Context, o kernel.OwnerID, c domain.Cursor, model string, backlogDepth int) (slicePlan, bool, error) {
	p := slicePlan{branch: c.BranchID, from: c.BranchUpToSeq + 1, to: c.BranchUpToSeq}
	if s.d.Conv == nil {
		return p, false, nil
	}
	before, err := s.d.Conv.ReadPhysicalRange(ctx, o, c.BranchID, max(p.from-domain.OverlapEntries, 2), p.from-1)
	if isGone(err) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	p.tree, p.head = before.TreeID, before.Head
	if p.head < p.from {
		return p, true, nil
	}
	ep, found, err := s.d.Conv.GetEpisode(ctx, c.BranchID)
	if err != nil {
		return p, false, err
	}
	if found {
		p.episode = ep.SummaryText
	}
	last, err := s.d.Conv.ReadPhysicalRange(ctx, o, c.BranchID, p.head, p.head)
	if err != nil {
		return p, false, err
	}
	var age time.Duration
	if len(last.Entries) > 0 && !last.Entries[0].At.IsZero() {
		age = s.d.Clock.Now().Sub(last.Entries[0].At)
	}
	budget := domain.CoarsenedSliceBudget(s.modelWindow(ctx, o, model), backlogDepth, age)
	type entry struct {
		seq kernel.Seq
		ev  []domain.Evidence
	}
	var (
		fresh []entry
		sizes []int
		used  int
	)
	err = s.pages(ctx, o, c.BranchID, p.from, func(entries []convdomain.PhysicalEntry) bool {
		for _, e := range entries {
			p.to = e.Ref.Seq
			n, ok := e.Entry.(wire.Node)
			if !ok {
				continue
			}
			ev := domain.MessageEvidence(n)
			size := domain.EstimateTokens(domain.SerializeEvidence(ev, budget))
			fresh, sizes, used = append(fresh, entry{e.Ref.Seq, ev}), append(sizes, size), used+size
		}
		return used <= budget
	})
	if err != nil || len(fresh) == 0 {
		// Entries past the cursor that are no messages settle it as read.
		return p, err == nil, err
	}
	fresh = fresh[:domain.FitSlice(sizes, budget)]
	var taken, overlap []domain.Evidence
	for _, e := range fresh {
		taken = append(taken, e.ev...)
	}
	for _, e := range before.Entries {
		if n, ok := e.Entry.(wire.Node); ok {
			overlap = append(overlap, domain.MessageEvidence(n)...)
		}
	}
	p.to = fresh[len(fresh)-1].seq
	p.overlap = domain.SerializeEvidence(overlap, domain.OverlapTokens)
	p.text = domain.SerializeEvidence(taken, budget)
	return p, true, nil
}

// pages reads b's entries from from on, a page at a time, while fn wants more
// and the head is not reached.
func (s *Service) pages(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, from kernel.Seq, fn func([]convdomain.PhysicalEntry) bool) error {
	for {
		sl, err := s.d.Conv.ReadPhysicalRange(ctx, o, b, from, from+pageEntries-1)
		if err != nil {
			return err
		}
		if len(sl.Entries) == 0 || !fn(sl.Entries) || sl.ToSeq >= sl.Head {
			return nil
		}
		from = sl.ToSeq + 1
	}
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// isGone reports a source branch or tree that no longer exists for reading.
func isGone(err error) bool {
	return errors.Is(err, convdomain.ErrBranchDeleted) || errors.Is(err, convdomain.ErrBranchNotFound) ||
		errors.Is(err, convdomain.ErrTreeNotFound)
}

func (s *Service) buildMaintenancePrompt(ctx context.Context, o kernel.OwnerID, p *slicePlan, explicitDiffs []string) string {
	var b strings.Builder
	b.WriteString("Perform incremental memory maintenance.\n\n")
	if overview := s.directoryOverview(ctx, o); overview != "" {
		b.WriteString("## Current Memory Directory Overview\n")
		b.WriteString(overview)
		b.WriteString("\n")
	}
	if len(explicitDiffs) > 0 {
		b.WriteString("## Explicit Manual Summary Edits (highest priority — update cards and record supersedes)\n")
		for _, d := range explicitDiffs {
			b.WriteString(d)
			b.WriteString("\n\n")
		}
	}
	if p == nil {
		b.WriteString("There is no new conversation to extract in this pass; apply the edits above, then reply with one line saying what changed.\n")
		return b.String()
	}
	if p.episode != "" {
		b.WriteString("## Prior Branch Episode Summary\n")
		b.WriteString(p.episode)
		b.WriteString("\n\n")
	}
	if p.overlap != "" {
		b.WriteString("## Context Before The Increment (already extracted; do not re-extract)\n")
		b.WriteString(p.overlap)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "## New Conversation Increment\nsource: {tree_id: %s, branch_id: %s, from_seq: %d, to_seq: %d}\n\n%s\n",
		p.tree, p.branch, p.from, p.to, p.text)
	fmt.Fprintf(&b, "\nYour final reply is stored as this conversation's episode summary (at most %d tokens): "+
		"what the conversation has covered so far, folding the prior episode summary and this increment together.\n", domain.EpisodeMaxTokens)
	return b.String()
}

func (s *Service) directoryOverview(ctx context.Context, o kernel.OwnerID) string {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil || len(listed) == 0 {
		return ""
	}
	var paths []string
	for p := range listed {
		if domain.IsCardRelPath(p) || strings.HasSuffix(p, "/"+domain.V2SummaryFilename) && domain.SectionOfRelPath(p) != "" {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	var b strings.Builder
	for i, p := range paths {
		if i == domain.OverviewMaxPaths {
			fmt.Fprintf(&b, "- … %d more (Glob the root to list them)\n", len(paths)-i)
			break
		}
		b.WriteString("- ")
		b.WriteString(p)
		b.WriteByte('\n')
	}
	return b.String()
}

// dispatchLibrarian takes the owner's single maintenance slot for plan (nil
// for a summary-only pass) under the run id the admission will give, then
// admits the hidden librarian run. The id follows from the admit key, so the
// slot names the real run from the start and no other run ever matches it.
func (s *Service) dispatchLibrarian(ctx context.Context, o kernel.OwnerID, scopeID string, epoch int64, model string, p *slicePlan, prompt string) error {
	if s.d.Admission == nil {
		return nil
	}
	key := rundomain.AdmitKey(fmt.Sprintf("memory-maintain-%s-%d-%d", scopeID, epoch, s.d.Clock.Now().UnixNano()))
	run := kernel.RunOf(rundomain.UserRootExec(o, key))
	var target domain.ActiveTarget
	if p != nil {
		target = domain.ActiveTarget{Branch: p.branch, ToSeq: p.to}
	}
	var acquired bool
	if err := s.tx.do(ctx, func(r Repos) (err error) {
		acquired, err = r.V2.TryAcquireActiveRun(o, scopeID, run, target, epoch)
		return err
	}); err != nil || !acquired {
		return err
	}
	release := func(cause error) error {
		err := s.tx.do(ctx, func(r Repos) error {
			_, err := r.V2.ReleaseActiveRun(o, scopeID, run, s.d.Clock.Now())
			return err
		})
		return errors.Join(cause, err)
	}
	rc := agentdomain.RunConfig{
		Model:        agentdomain.CatalogModelID(s.resolveModelID(ctx, o, model)),
		Mode:         agentdomain.ModeAgent,
		Instructions: domain.LibrarianSystemPrompt(s.d.Cloud.LocalRoot()),
		ToolGroups:   []string{toolsapp.GroupFS, toolsdomain.GroupInternal},
	}
	body, err := agentapp.EncodeRunConfig(rc, nil)
	if err != nil {
		return release(err)
	}
	sum := sha256.Sum256(body)
	userMsg, err := msg.UserInput(wire.Parts{wire.Text{Text: prompt}})
	if err != nil {
		return release(err)
	}
	out, err := s.d.Admission.AdmitMaintenance(ctx, kernel.Principal{Owner: o}, runapp.AdmitMaintenanceInput{
		Key: key, Message: userMsg, Config: rundomain.ConfigSnapshot{Body: body, Hash: sum[:], Mode: rc.Mode},
	})
	if err != nil {
		return release(err)
	}
	if out.Run != run {
		s.cancelRun(ctx, o, out.Run)
		return release(fmt.Errorf("memory: librarian admitted as %s, slot taken for %s", out.Run, run))
	}
	return nil
}

// cancelRun stops the librarian run, logging a failure: the run's writes are
// fenced anyway, so a failed stop costs tokens, not correctness.
func (s *Service) cancelRun(ctx context.Context, o kernel.OwnerID, run kernel.RunID) {
	if s.d.Exec == nil || run == "" {
		return
	}
	if _, err := s.d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: o, ID: kernel.ExecID(run), Reason: execdomain.UserStop}); err != nil {
		s.d.Log.WarnContext(ctx, "memory: cancel librarian run", "owner", o, "run", run, "err", err)
	}
}

// ReadAuthorizedSlice serves the librarian-only memory_read_slice tool: the
// calling run must hold the owner's maintenance slot, reads stay on the slot's
// source branch at or below its target sequence, and the result is redacted
// evidence.
func (s *Service) ReadAuthorizedSlice(ctx context.Context, owner kernel.OwnerID, run kernel.RunID, branch kernel.BranchID, from, to kernel.Seq) (string, error) {
	var st domain.MemoryState
	if err := s.tx.do(ctx, func(r Repos) (err error) {
		st, _, err = r.V2.GetState(owner, domain.DefaultScopeID)
		return err
	}); err != nil {
		return "", err
	}
	if run == "" || st.ActiveRunID != run || st.Active.Branch == "" || st.Active.Branch != branch || s.d.Conv == nil {
		return "", ErrUnauthorizedSlice
	}
	if to <= 0 || to > st.Active.ToSeq {
		to = st.Active.ToSeq
	}
	sl, err := s.d.Conv.ReadPhysicalRange(ctx, owner, branch, from, to)
	if err != nil {
		return "", err
	}
	var evs []domain.Evidence
	for _, e := range sl.Entries {
		if n, ok := e.Entry.(wire.Node); ok {
			evs = append(evs, domain.MessageEvidence(n)...)
		}
	}
	return domain.SerializeEvidence(evs, domain.NormalSliceTokens), nil
}
