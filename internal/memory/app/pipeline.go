package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var (
	succeeded = workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}
	invalid   = workdomain.Outcome{Kind: workdomain.OutcomeFailed, Class: "invalid"}
)

// fail is the outcome of a failed attempt: a lost lease yields to the
// holder that took the item over, anything else is retried by work.
func fail(err error) workdomain.Outcome { return workapp.Fail(err, nil) }

// state runs fn in a Tx without the user lock.
func (s *Service) state(ctx context.Context, fn func(tx store.Tx, r StateRepo) error) error {
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return fn(tx, s.d.Bind(tx).State) })
}

// Generate is upstream's startup for one run's end: the external content
// the run took in, then, for a user's new turn in the current epoch, the
// instructions seed, a prune, and the admission of the owner's due sessions
// to stage 1. A task queued before a reset still marks external-content
// pollution on its session and otherwise ends without writing.
func (s *Service) Generate(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalid
	}
	var (
		th    Thread
		known bool
		cur   bool
	)
	if err := s.read(ctx, func(r StateRepo) (err error) {
		th, known, cur = Thread{}, false, false
		if th, known, err = r.Thread(t.Owner, t.Branch); err != nil {
			return err
		}
		cur, err = current(r, t)
		return err
	}); err != nil {
		return fail(err)
	}
	var nodes []wire.Node
	if t.Wake || s.cfg.DisableOnExternalContext {
		if nodes, err = s.runNodes(ctx, t); err != nil && !errors.Is(err, ErrSourceGone) {
			return fail(err)
		}
	}
	pollute := s.cfg.DisableOnExternalContext && external(nodes)
	wantGenerate := t.Generate && cur && (!t.Wake || userTurn(nodes))
	if !pollute && !wantGenerate {
		return succeeded
	}
	if !known {
		th, err = s.ensureThread(ctx, t.Owner, "", t.Branch)
		if err != nil && !errors.Is(err, ErrSourceGone) {
			return fail(err)
		}
		known = err == nil
	}
	if pollute {
		if err := s.QueueIfSelected(ctx, t.Owner, t.Branch); err != nil {
			return fail(err)
		}
		th.Mode = ModePolluted
	}
	if !wantGenerate || !known || th.Mode != ModeEnabled || th.Delegate {
		return succeeded
	}
	s.prepare(ctx, t)
	if err := s.admit(ctx, t, s.candidates(ctx, t)); err != nil {
		return fail(err)
	}
	return succeeded
}

// runNodes are t's run's nodes on its session, oldest first.
func (s *Service) runNodes(ctx context.Context, t Task) ([]wire.Node, error) {
	var out []wire.Node
	for n, err := range s.d.Sources.Records(ctx, t.Owner, t.Branch) {
		if err != nil {
			return nil, err
		}
		if n.Superseded {
			continue
		}
		if n.Origin.Run == t.Run {
			out = append(out, n)
		} else if len(out) > 0 {
			break
		}
	}
	slices.Reverse(out)
	return out, nil
}

// userTurn reports that a wake run's turn was a user's: queued user input
// was delivered before its first reply. A wake that delivered only task
// notifications starts none.
func userTurn(nodes []wire.Node) bool {
	for _, n := range nodes {
		switch {
		case n.Role == wire.RoleAssistant:
			return false
		case n.Role == wire.RoleUser && n.ClientID != "" && !wire.IsNotice(n.Display):
			return true
		}
	}
	return false
}

func external(nodes []wire.Node) bool {
	return slices.ContainsFunc(nodes, func(n wire.Node) bool { return len(n.Annotations.Sources) > 0 })
}

// prepare seeds the extension instructions and prunes, as upstream's
// startup does before phase 1; both only log their failures.
func (s *Service) prepare(ctx context.Context, task Task) {
	o := task.Owner
	publish, err := s.d.Cloud.PrepareWrite(ctx, o, domain.InstructionsFile, []byte(domain.AdHocInstructions()), "")
	if err == nil {
		err = s.inTx(ctx, o, func(tx store.Tx, r StateRepo) error {
			if cur, err := current(r, task); err != nil || !cur {
				return err
			}
			return publish(ctx, tx)
		})
	}
	if err != nil && !errors.Is(err, ErrConflict) {
		s.d.Log.WarnContext(ctx, "memory: seed extension instructions", "owner", o, "err", err)
	}
	var pruned int64
	err = s.inTx(ctx, o, func(_ store.Tx, r StateRepo) (err error) {
		pruned, err = r.Prune(o, s.now()-int64(s.cfg.MaxUnusedDays)*86400, domain.PruneBatchSize)
		return err
	})
	if err != nil {
		s.d.Log.WarnContext(ctx, "memory: prune stage-1 outputs", "owner", o, "err", err)
	} else if pruned > 0 {
		s.d.Log.InfoContext(ctx, "memory: pruned stale stage-1 outputs", "owner", o, "rows", pruned)
	}
}

// candidates are the owner's sessions but the current one whose last
// activity is within [now-MaxRolloutAgeDays, now-MinRolloutIdleHours],
// newest first; a failed read only logs and leaves none.
func (s *Service) candidates(ctx context.Context, t Task) []Activity {
	now := s.d.Clock.Now()
	out, err := s.d.Sources.Recent(ctx, t.Owner, t.Branch, now.Add(-time.Duration(s.cfg.MaxRolloutAgeDays)*24*time.Hour),
		now.Add(-time.Duration(s.cfg.MinRolloutIdleHours)*time.Hour), domain.ScanLimit)
	if err != nil {
		s.d.Log.WarnContext(ctx, "memory: read stage-1 candidates", "owner", t.Owner, "err", err)
	}
	return out
}

// needThreadsError aborts admit's write Tx when up to room highest-priority
// candidates have no memory_threads row yet so their lineage can be resolved
// outside the write lock (avoiding nested Tx on SQLite and bounding work to
// available room instead of scanning all candidates).
type needThreadsError struct{ branches []kernel.BranchID }

func (needThreadsError) Error() string { return "memory: resolve candidate lineage" }

// admit queues stage-1 jobs under the user lock: candidates newest first,
// skipping a session not enabled for memory, with a live job or with no
// newer watermark, until the owner holds the running cap of live jobs
// (queued ones count, so retries never exceed it). A session memory has
// not met (an imported root or an uncompacted fork) resolves its lineage
// lazily outside the write Tx only while room > 0 and epoch is current, so
// forks inherit any ancestor restriction while roots take the deployment's
// mode. Then it asks ensurePhase2, so a trigger that queues none queues the
// consolidation.
func (s *Service) admit(ctx context.Context, t Task, candidates []Activity) error {
	gone := map[kernel.BranchID]bool{}
	for {
		err := s.inTx(ctx, t.Owner, func(tx store.Tx, r StateRepo) error {
			if cur, err := current(r, t); err != nil || !cur {
				return err
			}
			cur := Task{Owner: t.Owner, Epoch: t.Epoch, Model: t.Model}
			live, err := s.liveStage1(ctx, tx, r, cur, "")
			if err != nil {
				return err
			}
			room := s.cfg.MaxRolloutsPerStartup - len(live)
			var missing []kernel.BranchID
			for _, c := range candidates {
				if room <= 0 || len(missing) >= room {
					break
				}
				if gone[c.Branch] {
					continue
				}
				th, ok, err := r.Thread(t.Owner, c.Branch)
				if err != nil {
					return err
				}
				if !ok {
					missing = append(missing, c.Branch)
					continue
				}
				if len(missing) > 0 {
					continue
				}
				watermark := c.At.Unix()
				w, done, err := r.Watermark(t.Owner, th.Source)
				if err != nil {
					return err
				}
				if th.Mode != ModeEnabled || th.Delegate || live[th.Source] || done && w >= watermark {
					continue
				}
				job := cur
				job.Branch, job.Thread, job.Watermark = c.Branch, th.Source, watermark
				if err := s.enqueue(ctx, tx, KindStage1, stage1Key(t.Owner, t.Epoch, th.Source), job, time.Time{}); err != nil {
					return err
				}
				room--
			}
			if len(missing) > 0 {
				return needThreadsError{branches: missing}
			}
			return s.ensurePhase2(ctx, tx, r, cur, "")
		})
		var need needThreadsError
		if !errors.As(err, &need) {
			return err
		}
		for _, b := range need.branches {
			if _, err := s.ensureThread(ctx, t.Owner, "", b); errors.Is(err, ErrSourceGone) {
				gone[b] = true
			} else if err != nil {
				return err
			}
		}
	}
}

// newMode is the mode of a session memory meets for the first time: new
// sessions are learned from unless generate_memories is off.
func (s *Service) newMode() string {
	if s.cfg.GenerateMemories {
		return ModeEnabled
	}
	return ModeDisabled
}

// Stage1 is one session's extraction at one watermark. A job of an older
// epoch, or one whose watermark an earlier attempt already recorded, ends
// without a call. Its commit records the output, or the removal of the
// session's older one, and the watermark, fenced by the item's lease; the
// last stage-1 job of the owner to end queues the consolidation.
func (s *Service) Stage1(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalid
	}
	var stale bool
	err = s.read(ctx, func(r StateRepo) error {
		cur, err := current(r, t)
		if err != nil {
			return err
		}
		w, ok, err := r.Watermark(t.Owner, t.Thread)
		stale = !cur || ok && w >= t.Watermark
		return err
	})
	if err != nil {
		return fail(err)
	}
	if stale {
		return succeeded
	}
	out, err := s.extract(ctx, t, in.Lease)
	if err != nil {
		s.d.Log.WarnContext(ctx, "memory: stage-1 job failed", "owner", t.Owner, "thread", t.Thread, "err", err)
		return fail(err)
	}
	err = s.inTx(ctx, t.Owner, func(tx store.Tx, r StateRepo) error {
		if cur, err := current(r, t); err != nil || !cur {
			return err
		}
		if err := r.CompleteStage1(t.Owner, t.Thread, t.Watermark, out, s.now()); err != nil {
			return err
		}
		return s.ensurePhase2(ctx, tx, r, t, in.ItemID)
	}, store.Fenced(in.Lease))
	if err != nil {
		return fail(err)
	}
	return succeeded
}

// extract samples one source: a session that is gone or no longer enabled,
// or an empty summary, is no output; a reply outside the contract fails.
func (s *Service) extract(ctx context.Context, t Task, lease kernel.LeaseRef) (*domain.Stage1Result, error) {
	meta, th, err := s.lookup(ctx, t.Owner, t.Thread)
	if err != nil || meta == nil {
		return nil, err
	}
	model := t.Model
	if s.cfg.ExtractModel != "" {
		model = s.cfg.ExtractModel
	}
	evidence, err := domain.RecentEvidence(s.d.Sources.Records(ctx, t.Owner, th.Branch))
	if errors.Is(err, ErrSourceGone) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	limit := domain.RolloutTokenLimit(s.d.Models.ContextWindow(ctx, t.Owner, model))
	inputs := domain.StageOneInput(*meta, domain.SerializeEvidence(evidence, limit))
	raw, err := s.d.Models.Extract(ctx, Call{Owner: t.Owner, Model: model, Lease: lease}, domain.StageOneInstruction(), inputs)
	if err != nil {
		return nil, err
	}
	summary, slug, err := domain.ParseStageOneOutput(raw)
	if err != nil || strings.TrimSpace(summary) == "" {
		return nil, err
	}
	return &domain.Stage1Result{Summary: summary, Slug: slug}, nil
}

// lookup resolves a source to its session: nil when the session is gone
// or not enabled. The session endpoint is the source's locator; no working
// directory or git branch is invented.
func (s *Service) lookup(ctx context.Context, o kernel.OwnerID, source string) (*domain.SourceMetadata, Thread, error) {
	var (
		th Thread
		ok bool
	)
	err := s.read(ctx, func(r StateRepo) (err error) {
		th, ok, err = r.ThreadBySource(o, source)
		return err
	})
	if err != nil || !ok || th.Mode != ModeEnabled {
		return nil, th, err
	}
	alive, err := s.d.Sources.Alive(ctx, o, th.Branch)
	if err != nil || !alive {
		return nil, th, err
	}
	return &domain.SourceMetadata{ThreadID: source, RolloutPath: "/v1/sessions/" + string(th.Branch)}, th, nil
}

// Stage1Ended is the end of a stage-1 job that did not succeed, out of
// retries or voided, in the Tx that ends it: the watermark is recorded so
// the same watermark is not extracted again, and the last job of the owner
// to end queues the consolidation.
func (s *Service) Stage1Ended(ctx context.Context, tx store.Tx, id workdomain.ItemID, payload []byte) error {
	t, err := ParseTask(payload)
	if err != nil {
		return err
	}
	r := s.d.Bind(tx).State
	if err := r.LockUser(t.Owner); err != nil {
		return err
	}
	if cur, err := current(r, t); err != nil || !cur {
		return err
	}
	if err := r.MarkStage1(t.Owner, t.Thread, t.Watermark); err != nil {
		return err
	}
	return s.ensurePhase2(ctx, tx, r, t, id)
}
