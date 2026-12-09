package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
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
		alive, err := s.runAlive(ctx, st)
		if err != nil {
			return s.failed(ctx, err)
		}
		if alive {
			return succeededOutcome
		}
		// The holder ended without its RunEnded reaching memory: free the slot,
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
	if err := s.ensureLegacyMigrated(ctx, t.Owner, t.ScopeID, st.ResetEpoch); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	if chosen == "" {
		if err := s.tx.do(ctx, func(r Repos) error {
			set, _, err := r.Settings.Get(ctx, t.Owner)
			if err != nil {
				return err
			}
			chosen = set.Model()
			return nil
		}); err != nil {
			return s.failed(ctx, err)
		}
	}
	if err := s.runPendingBackfill(ctx, t.Owner, t.ScopeID, st.ResetEpoch, now); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	listed, err := s.d.Cloud.List(ctx, t.Owner)
	if err != nil {
		return s.failed(ctx, err)
	}
	s.selfHealStaleLocalSummaries(ctx, t.Owner, t.ScopeID, st, listed, now)
	explicitDiffs, handed, err := s.absorbManualEditsWithListed(ctx, t.Owner, t.ScopeID, st.ResetEpoch, listed)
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
	model, err := s.maintenanceModel(ctx, t.Owner, chosen)
	if err != nil {
		return s.failed(ctx, err)
	}
	var (
		plan    *pullPlan
		waiting bool
	)
	for _, c := range due {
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
		if p.to <= c.BranchUpToSeq || !p.hasItems {
			// Nothing new past the cursor or nothing in it to read: settle it
			// without extraction. Inside the commit transaction, re-check the
			// live branch head via lock-free ReadView so a concurrent message
			// appended after the read snapshot keeps the branch due without
			// inverting the conv_branches -> memory_state lock order on
			// PostgreSQL.
			settleTo := p.to
			if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				r := s.d.Bind(tx)
				if err := r.V2.LockScope(t.Owner, t.ScopeID); err != nil {
					return err
				}
				var nextDue *time.Time
				if settleTo < p.head {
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
		if model == "" {
			// No text model is configured yet: this branch waits, due, until
			// the owner picks a memory model or configures a default model.
			waiting = true
			continue
		}
		plan = &p
		break
	}
	if (plan == nil && len(explicitDiffs) == 0) || model == "" {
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

// selfHealStaleLocalSummaries heals the Desktop crash window where a
// foreground Write/Edit published a card to local disk and crashed before
// enqueueing memory.refresh: if no KindRefresh is already live and any
// existing summary's current card-only render differs from its stored
// last_generated_summaries baseline, schedule an idempotent KindRefresh.
func (s *Service) selfHealStaleLocalSummaries(ctx context.Context, o kernel.OwnerID, scopeID string, st domain.MemoryState, listed map[string]domain.ListedFile, now time.Time) {
	if s.d.Cloud == nil || s.d.Cloud.LocalRoot() == "" || s.d.Work == nil || len(st.LastGeneratedSummaries) == 0 {
		return
	}
	if live, err := s.hasLiveWork(ctx, KindRefresh, refreshKey(o, scopeID, st.ResetEpoch)); err != nil {
		s.d.Log.WarnContext(ctx, "memory: check live refresh for local self-heal", "owner", o, "err", err)
		return
	} else if live {
		return
	}
	cardsBySection, err := s.loadAllSectionCards(ctx, o, listed)
	if err != nil {
		s.d.Log.WarnContext(ctx, "memory: load local cards for self-heal", "owner", o, "err", err)
		return
	}
	statsMap, err := s.loadStatsMap(ctx, o, scopeID, st.ResetEpoch)
	if err != nil {
		if !errors.Is(err, domain.ErrEpochMismatch) {
			s.d.Log.WarnContext(ctx, "memory: load stats for local self-heal", "owner", o, "err", err)
		}
		return
	}
	stale := false
	for sumPath, baseline := range st.LastGeneratedSummaries {
		sec := domain.SectionOfRelPath(sumPath)
		if sec == "" || sumPath != domain.SummaryRelPathOfSection(sec) {
			continue
		}
		joined := normalizeStatsForCards(statsMap, cardsBySection[sec], true)
		active := domain.SelectActiveCards(cardsBySection[sec], joined, now, defaultActiveCardCap)
		rendered := domain.RenderSummary(active, domain.SummaryMaxTokens, domain.SummaryMaxLines)
		if domain.CanonicalText(rendered) != domain.CanonicalText(domain.CardOnlySummary(baseline)) {
			stale = true
			break
		}
	}
	if !stale {
		return
	}
	if err := s.inEpoch(ctx, o, scopeID, st.ResetEpoch, func(txCtx context.Context, tx store.Tx, _ Repos) error {
		return s.scheduleRefreshTx(txCtx, tx, o, scopeID, st.ResetEpoch, now)
	}); err != nil {
		s.d.Log.WarnContext(ctx, "memory: schedule refresh for stale local summary", "owner", o, "err", err)
	}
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

// maintenanceModel is the memory model in force: the one the owner chose, else
// the deployment's memory default, else the owner's first text-capable user
// agent preset model, else the deployment default agent model
// (modelapp.Defaults), whichever first writes text.
func (s *Service) maintenanceModel(ctx context.Context, o kernel.OwnerID, owners string) (string, error) {
	if owners != "" {
		ok, err := s.isTextToolModel(ctx, o, owners)
		if err != nil || ok {
			return owners, err
		}
	}
	return s.DefaultModel(ctx, o)
}

// runAlive reports whether st.ActiveRunID has not ended. Any store error other
// than ErrRunNotFound is returned so a passing outage never frees a live run's
// slot.
func (s *Service) runAlive(ctx context.Context, st domain.MemoryState) (bool, error) {
	if s.d.Runs == nil {
		return false, nil
	}
	rec, err := s.d.Runs.Get(ctx, st.ActiveRunID)
	if err == nil {
		return !rec.Ended(), nil
	}
	if errors.Is(err, rundomain.ErrRunNotFound) {
		return false, nil
	}
	return false, err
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
	return pullPlan{
		tree:     probe.Tree,
		branch:   c.BranchID,
		from:     probe.FromSeq,
		to:       probe.ToSeq,
		head:     probe.Head,
		hasItems: probe.HasItems,
	}, true, nil
}

func buildMaintenancePrompt(p *pullPlan, explicitDiffs []string) string {
	var b strings.Builder
	b.WriteString("Perform incremental memory maintenance.\n\n")
	if len(explicitDiffs) > 0 {
		b.WriteString("## Explicit Manual Summary Edits (highest priority — update cards to match the user's intent)\n")
		for _, d := range explicitDiffs {
			b.WriteString(d)
			b.WriteString("\n\n")
		}
	}
	if p == nil {
		b.WriteString("There is no new conversation to extract in this pass; apply the edits above, then reply with one line saying what changed.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "## New Conversation Range\nsource: {tree_id: %s, session_id: %s, from_seq: %d, to_seq: %d}\n\n"+
		"Use ReadSession(session_id: %q, from_seq: %d, to_seq: %d, includeContext: true) to pull this range (follow nextCursor while hasMore is true; pass includeOutputs: true when full tool outputs matter), and use Glob/Read on the memory root to inspect existing cards before editing.\n",
		p.tree, p.branch, p.from, p.to, p.branch, p.from, p.to)
	b.WriteString("\nWhen finished, reply with one concise line saying what changed.\n")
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
			return ErrBusy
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
		acquired, err := r.V2.TryAcquireActiveRun(o, scopeID, out.Run, target, handed, epoch)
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
