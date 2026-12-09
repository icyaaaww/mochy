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
	convapp "github.com/mochyai/mochy/internal/conversation/app"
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

var errSlotContended = errors.New("memory: maintenance slot or target changed before commit")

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
		enabled, chosen, st = false, "", domain.MemoryState{}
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
		alive, waitUntil, err := s.runAlive(ctx, st, now)
		if err != nil {
			return s.failed(ctx, err)
		}
		if alive {
			if waitUntil != nil {
				return s.retryAt(ctx, t, st.ResetEpoch, *waitUntil)
			}
			return succeededOutcome
		}
		// The holder ended without its RunEnded reaching memory, or its
		// dispatch reservation expired without admission: free the slot,
		// enqueue a summary refresh in the same Tx, and keep its cursor intact.
		staleRun := st.ActiveRunID
		var (
			nextSt   domain.MemoryState
			released bool
		)
		if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			nextSt, released = domain.MemoryState{}, false
			r := s.d.Bind(tx)
			var err error
			released, err = r.V2.ReleaseActiveRun(t.Owner, t.ScopeID, staleRun, now)
			if err != nil || !released {
				return err
			}
			nextSt, _, err = r.V2.GetState(t.Owner, t.ScopeID)
			if err != nil {
				return err
			}
			return s.scheduleRefreshTx(ctx, tx, t.Owner, t.ScopeID, nextSt.ResetEpoch, now)
		}); err != nil {
			return s.failed(ctx, err)
		}
		if released {
			st = nextSt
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
	explicitDiffs, handed, err := s.AbsorbManualEdits(ctx, t.Owner, t.ScopeID, st.ResetEpoch)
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
		plan    *pullPlan
		model   string
		waiting bool
	)
	for _, c := range due {
		closed, err := s.closeIfLegacyDisabled(ctx, t.Owner, t.ScopeID, c.BranchID)
		if err != nil {
			return s.failed(ctx, err)
		}
		if closed {
			continue
		}
		p, alive, err := s.planPullRange(ctx, t.Owner, c)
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
		var (
			m    string
			skip bool
		)
		if p.to > c.BranchUpToSeq && p.hasItems {
			m, skip, err = s.extractionModel(ctx, t.Owner, chosen, c.LastRunModel, st.LastToolModel)
			if err != nil {
				return s.failed(ctx, err)
			}
			if m == "" && !skip {
				// No text model can read this range yet: it waits, due, until one
				// is configured or the owner chats with one.
				waiting = true
				continue
			}
		}
		if skip || p.to <= c.BranchUpToSeq || !p.hasItems {
			// Nothing new past the cursor, nothing in it to read, or a range its
			// own model (one that writes no text) produced: settle it without
			// extraction. Inside the commit transaction, re-check the live branch
			// head via lock-free ReadView so a concurrent message appended after
			// the read snapshot keeps the branch due without inverting the
			// conv_branches -> memory_state lock order on PostgreSQL.
			settleTo := p.to
			if skip {
				settleTo = p.head
			}
			if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				r := s.d.Bind(tx)
				if err := r.V2.LockScope(t.Owner, t.ScopeID); err != nil {
					return err
				}
				var nextDue *time.Time
				if !skip && settleTo < p.head {
					nextDue = &now
				} else if s.d.Conv != nil {
					v, err := s.d.Conv.Bind(tx, nil).Branches().ReadView(ctx, c.BranchID)
					if err != nil && !isGone(err) {
						return err
					}
					if err == nil && v.Head > settleTo {
						nextDue = &now
					}
				}
				_, err := r.V2.AdvanceCursor(t.Owner, t.ScopeID, c.BranchID, settleTo, nextDue, st.ResetEpoch)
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
	prompt := buildMaintenancePrompt(plan, explicitDiffs)
	if err := s.dispatchLibrarian(ctx, in.Lease, t.Owner, t.ScopeID, st.ResetEpoch, model, plan, handed, prompt); err != nil {
		if errors.Is(err, domain.ErrEpochMismatch) {
			return succeededOutcome
		}
		return s.failed(ctx, err)
	}
	return succeededOutcome
}

// closeIfLegacyDisabled walks b's fork path against legacy memory_threads and
// closes b's cursor if any ancestor carries ModeDisabled. This covers sparse
// pre-upgrade fork chains (e.g. disabled A -> cursor-less B -> C) that the SQL
// migration's cursor-only recursion could not traverse without crossing
// contexts.
func (s *Service) closeIfLegacyDisabled(ctx context.Context, o kernel.OwnerID, scope string, b kernel.BranchID) (closed bool, err error) {
	path := []kernel.BranchID{b}
	if s.d.Conv != nil {
		if err := s.d.Conv.View(ctx, func(ctx context.Context, r convapp.Reads) error {
			path = []kernel.BranchID{b}
			v, err := r.Branches().WriteView(ctx, b)
			if isGone(err) {
				return nil
			}
			if err != nil {
				return err
			}
			for _, seg := range v.Path {
				if seg.Branch != b {
					path = append(path, seg.Branch)
				}
			}
			return nil
		}); err != nil {
			return false, err
		}
	}
	err = s.tx.do(ctx, func(r Repos) error {
		closed = false
		for _, br := range path {
			th, ok, err := r.State.Thread(o, br)
			if err != nil {
				return err
			}
			if ok && legacyClosed(th) {
				if _, err := r.V2.MarkCursorClosed(o, scope, b); err != nil {
					return err
				}
				closed = true
				return nil
			}
		}
		return nil
	})
	return closed, err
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

// runAlive reports whether st.ActiveRunID has not ended. Read-only fallback:
// when a legacy two-Tx reservation left an un-admitted active_run_id with a
// non-expired dispatch_deadline, keep it alive until that deadline passes so
// rolling upgrades drain cleanly. Any other store error is returned so a
// passing outage never frees a live run's slot.
func (s *Service) runAlive(ctx context.Context, st domain.MemoryState, now time.Time) (alive bool, waitUntil *time.Time, err error) {
	if s.d.Runs != nil {
		rec, err := s.d.Runs.Get(ctx, st.ActiveRunID)
		if err == nil {
			return !rec.Ended(), nil, nil
		}
		if !errors.Is(err, rundomain.ErrRunNotFound) {
			return false, nil, err
		}
	}
	if st.DispatchDeadline != nil && now.Before(*st.DispatchDeadline) {
		return true, st.DispatchDeadline, nil
	}
	return false, nil, nil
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
	return slices.ContainsFunc(rs, func(r rundomain.Record) bool {
		return !runapp.RecordProps(ctx, s.d.Log, r).Hidden
	}), nil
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

type pullPlan struct {
	tree     kernel.TreeID
	branch   kernel.BranchID
	from     kernel.Seq
	to       kernel.Seq
	head     kernel.Seq
	episode  string
	hasItems bool
}

// planPullRange inspects the next unprocessed physical sequence window of c
// (at most domain.MaxMaintainSeqSpan entries) via run/app.SessionReads.ProbeRange
// without serializing conversation transcripts into the maintenance prompt.
func (s *Service) planPullRange(ctx context.Context, o kernel.OwnerID, c domain.Cursor) (pullPlan, bool, error) {
	if s.d.Sessions == nil {
		return pullPlan{}, false, errors.New("memory: SessionReads dependency is required for pull-mode maintenance")
	}
	from := max(c.BranchUpToSeq+1, 2)
	capTo := from + domain.MaxMaintainSeqSpan - 1
	probe, err := s.d.Sessions.ProbeRange(ctx, o, c.BranchID, from, capTo)
	if isGone(err) {
		return pullPlan{}, false, nil
	}
	if err != nil {
		return pullPlan{}, false, err
	}
	var episode string
	if probe.HasItems && probe.ToSeq > c.BranchUpToSeq && s.d.Conv != nil {
		if err := s.d.Conv.View(ctx, func(ctx context.Context, r convapp.Reads) error {
			episode = ""
			ep, ok, err := r.Branches().GetEpisode(ctx, c.BranchID)
			if err != nil {
				return err
			}
			if ok && ep.CoveredUpToSeq <= c.BranchUpToSeq {
				episode = strings.TrimSpace(ep.SummaryText)
			}
			return nil
		}); err != nil {
			return pullPlan{}, false, err
		}
	}
	return pullPlan{
		tree:     probe.Tree,
		branch:   c.BranchID,
		from:     probe.FromSeq,
		to:       probe.ToSeq,
		head:     probe.Head,
		episode:  episode,
		hasItems: probe.HasItems,
	}, true, nil
}

func buildMaintenancePrompt(p *pullPlan, explicitDiffs []string) string {
	var b strings.Builder
	b.WriteString("Perform incremental memory maintenance.\n\n")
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
	fmt.Fprintf(&b, "## New Conversation Range\nsource: {tree_id: %s, session_id: %s, from_seq: %d, to_seq: %d}\n\n"+
		"Use ReadSession(session_id: %q, from_seq: %d, to_seq: %d, includeContext: true) to pull this range (follow nextCursor while hasMore is true; pass includeOutputs: true when full tool outputs matter), and use Glob/Read on the memory root to inspect existing cards before editing.\n",
		p.tree, p.branch, p.from, p.to, p.branch, p.from, p.to)
	fmt.Fprintf(&b, "\nYour final reply is stored as this conversation's episode summary (at most %d tokens): "+
		"what the conversation has covered so far, folding the prior episode summary and this range together.\n", domain.EpisodeMaxTokens)
	return b.String()
}

// dispatchLibrarian prepares the hidden maintenance run outside the write
// transaction and then atomically locks memory_state, re-verifies epoch, reset
// state, slot, cursor, and manual-edit baselines, admits the hidden run via
// Admission.AdmitIn, and acquires the slot in a single transaction. If
// TryAcquireActiveRun returns acquired=false, returning errSlotContended rolls
// back the entire transaction (leaving zero orphan tree or run).
func (s *Service) dispatchLibrarian(ctx context.Context, lease kernel.LeaseRef, o kernel.OwnerID, scopeID string, epoch int64, model string, p *pullPlan, handed map[string]domain.HandedEdit, prompt string) error {
	if s.d.Admission == nil {
		return nil
	}
	now := s.d.Clock.Now()
	key := rundomain.AdmitKey(fmt.Sprintf("memory-maintain-%s-%d-%d", scopeID, epoch, now.UnixNano()))
	var target domain.ActiveTarget
	if p != nil {
		target = domain.ActiveTarget{Branch: p.branch, ToSeq: p.to}
	}
	modelID, err := s.resolveModelID(ctx, o, model)
	if err != nil {
		return err
	}
	rc := agentdomain.RunConfig{
		Source:       agentdomain.PresetRef{Kind: agentdomain.RefBuiltin, ID: rundomain.MaintenancePresetID},
		Model:        agentdomain.CatalogModelID(modelID),
		Mode:         agentdomain.ModeAgent,
		Instructions: domain.LibrarianSystemPrompt(s.d.Cloud.LocalRoot()),
		ToolGroups:   []string{toolsapp.GroupFS, toolsdomain.GroupSessions},
		Hidden:       true,
	}
	body, err := agentapp.EncodeRunConfig(rc, nil)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	userMsg, err := msg.UserInput(wire.Parts{wire.Text{Text: prompt}})
	if err != nil {
		return err
	}
	principal := kernel.Principal{Owner: o}
	plan, err := s.d.Admission.PlanHidden(ctx, principal, runapp.AdmitHiddenInput{
		Key:     key,
		Kind:    rundomain.KindMemoryMaintenance,
		Message: userMsg,
		Config:  rundomain.ConfigSnapshot{Body: body, Hash: sum[:], Mode: rc.Mode},
	})
	if err != nil {
		return err
	}
	var txOpts []store.TxOption
	if lease.Key != "" {
		txOpts = append(txOpts, store.Fenced(lease))
	}
	err = s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if lease.Key != "" {
			if err := s.d.DB.Leases().Check(tx, lease); err != nil {
				return err
			}
		}
		r := s.d.Bind(tx)
		if err := r.V2.LockScope(o, scopeID); err != nil {
			return err
		}
		st, _, err := r.V2.GetState(o, scopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch != epoch {
			return domain.ErrEpochMismatch
		}
		if busy, err := s.resetBusy(ctx, tx, o); err != nil {
			return err
		} else if busy {
			return domain.ErrEpochMismatch
		}
		if st.ActiveRunID != "" {
			return errSlotContended
		}
		if p != nil {
			cur, ok, err := r.V2.GetCursor(o, scopeID, p.branch)
			if err != nil {
				return err
			}
			if !ok || cur.Closed || cur.BranchUpToSeq >= p.to {
				return errSlotContended
			}
		}
		for rel, h := range handed {
			if st.LastTokens[rel] != h.BaseToken {
				return errSlotContended
			}
		}
		out, err := s.d.Admission.AdmitIn(ctx, tx, principal, plan)
		if err != nil {
			return err
		}
		acquired, err := r.V2.TryAcquireActiveRun(o, scopeID, out.Run, target, handed, nil, epoch)
		if err != nil {
			return err
		}
		if !acquired {
			return errSlotContended
		}
		return nil
	}, txOpts...)
	if errors.Is(err, errSlotContended) {
		return nil
	}
	return err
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
