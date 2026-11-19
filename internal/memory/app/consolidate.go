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

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The reasons a consolidation step failed, upstream's phase2.rs codes; the
// failed attempt carries one as its class.
const (
	ReasonPrepare     = "failed_prepare_workspace"
	ReasonLoad        = "failed_load_stage1_outputs"
	ReasonSync        = "failed_sync_workspace_inputs"
	ReasonAgent       = "failed_agent"
	ReasonInvalid     = "failed_invalid_artifacts"
	ReasonConfirm     = "failed_confirm_ownership"
	ReasonCommit      = "failed_workspace_commit"
	ReasonWorkspaceIO = "failed_workspace_status"
)

// errYielded ends a consolidation that stopped for a drain before its
// push: nothing outside its workspace was written.
var errYielded = errors.New("memory consolidation yielded")

// Consolidate is upstream's phase 2 for the owner's one consolidation:
// pull the memory root, select the stage-1 outputs, sync them in, diff
// against the baseline, run the agent, validate, confirm the lease, push,
// and commit the selection with the new baseline. A drain before the push
// yields without spending a retry; once the push starts it runs to its end.
// A consolidation queued before a reset, or meeting a live one, ends
// without writing.
func (s *Service) Consolidate(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalid
	}
	var stale bool
	err = s.state(ctx, func(tx store.Tx, r StateRepo) error {
		cur, err := current(r, t)
		if err != nil || !cur {
			stale = !cur
			return err
		}
		stale, err = s.laneBusy(ctx, tx, t.Owner, in.ItemID)
		return err
	})
	if err != nil {
		return fail(err)
	}
	if stale {
		return succeeded
	}
	reason, err := s.phase2(ctx, t, in)
	switch {
	case errors.Is(err, errYielded):
		return workdomain.Outcome{Kind: workdomain.OutcomeYielded}
	case err != nil:
		s.d.Log.ErrorContext(ctx, "memory: phase 2 failed", "owner", t.Owner, "reason", reason, "err", err)
		o := fail(err)
		if o.Kind == workdomain.OutcomeFailed {
			o.Class = reason
		}
		return o
	}
	return succeeded
}

func (s *Service) phase2(ctx context.Context, t Task, in workapp.AttemptInput) (string, error) {
	// run ends every step before the push; a drain cancels it.
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-in.Yield:
			cancel()
		case <-run.Done():
		}
	}()
	yielded := func() bool {
		select {
		case <-in.Yield:
			return true
		default:
			return false
		}
	}
	failed := func(reason string, err error) (string, error) {
		if yielded() {
			return "", errYielded
		}
		return reason, err
	}
	pulled, tokens, err := s.pull(run, t.Owner)
	if err != nil {
		return failed(ReasonPrepare, err)
	}
	w := domain.NewWorkspace(pulled)
	extensions := w.HasDir("extensions")
	var base map[string][]byte
	if err := s.read(run, func(r StateRepo) (err error) {
		base, err = r.Baseline(t.Owner)
		return err
	}); err != nil {
		return failed(ReasonPrepare, err)
	}
	if base == nil {
		base = w.Files()
	}
	selected, err := s.selectPhase2(run, t.Owner)
	if err != nil {
		return failed(ReasonLoad, err)
	}
	w.SyncRollouts(selected, s.cfg.MaxRawMemoriesForConsolidation)
	w.PruneResources(s.d.Clock.Now())
	keys := make([]domain.Stage1Key, len(selected))
	for i, o := range selected {
		keys[i] = o.Key()
	}
	diff := domain.DiffFiles(base, w.Files())
	if !diff.Changed() && w.Validate() == nil {
		return s.commit(ctx, t, in, keys, nil, 0)
	}
	w.WriteDiff(diff)
	model := t.Model
	if s.cfg.ConsolidationModel != "" {
		model = s.cfg.ConsolidationModel
	}
	if err := s.d.Models.Consolidate(run, Call{Owner: t.Owner, Model: model, Lease: in.Lease}, w,
		domain.ConsolidationPrompt(domain.WorkspaceRoot, extensions)); err != nil {
		return failed(ReasonAgent, err)
	}
	if err := run.Err(); err != nil {
		return failed(ReasonAgent, err)
	}
	if err := w.Validate(); err != nil {
		return failed(ReasonInvalid, err)
	}
	w.RemoveDiff()
	if err := s.d.DB.InTx(run, func(context.Context, store.Tx) error { return nil }, store.Fenced(in.Lease)); err != nil {
		return failed(ReasonConfirm, err)
	}
	// The last point to yield: the push is the first write outside the
	// workspace, so from here the consolidation runs to its end on ctx.
	if yielded() {
		return "", errYielded
	}
	files := w.Files()
	if err := s.push(ctx, t.Owner, pulled, tokens, files); err != nil {
		return ReasonCommit, err
	}
	cooldown := time.Duration(0)
	if len(keys) > 0 {
		cooldown = domain.SuccessCooldown
	}
	return s.commit(ctx, t, in, keys, files, cooldown)
}

// commit records the consolidation in the Tx fenced by its lease: the
// selection, the readiness count, the new baseline when it pushed one, and
// the cooldown. Only a consolidation that consolidated some output starts
// the cooldown, so one with nothing to consolidate does not hold off the
// next for 6 hours.
func (s *Service) commit(ctx context.Context, t Task, in workapp.AttemptInput, keys []domain.Stage1Key, baseline map[string][]byte, cooldown time.Duration) (string, error) {
	err := s.inTx(ctx, t.Owner, func(_ store.Tx, r StateRepo) error {
		if cur, err := current(r, t); err != nil || !cur {
			return err
		}
		if baseline != nil {
			if err := r.SaveBaseline(t.Owner, baseline); err != nil {
				return err
			}
		}
		return r.CompletePhase2(t.Owner, keys, cooldown, s.now())
	}, store.Fenced(in.Lease))
	if err != nil {
		return ReasonCommit, err
	}
	return "", nil
}

// pull reads the owner's memory root: every file and its entry token.
func (s *Service) pull(ctx context.Context, o kernel.OwnerID) (map[string][]byte, map[string]string, error) {
	listed, err := s.d.Cloud.List(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	files, tokens := map[string][]byte{}, map[string]string{}
	for p := range listed {
		if c, err := domain.ScopedPath(p); err != nil || c != p {
			continue
		}
		b, token, err := s.d.Cloud.Read(ctx, o, p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		files[p], tokens[p] = b, token
	}
	return files, tokens, nil
}

// push writes what the consolidation changed, each file on the token it
// was pulled at, then removes what it deleted: a file the user changed
// meanwhile fails the push instead of being overwritten.
func (s *Service) push(ctx context.Context, o kernel.OwnerID, pulled map[string][]byte, tokens map[string]string, files map[string][]byte) error {
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if old, ok := pulled[p]; ok && string(old) == string(files[p]) {
			continue
		}
		if err := s.d.Cloud.Write(ctx, o, p, files[p], tokens[p]); err != nil {
			return fmt.Errorf("push %s: %w", p, err)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(pulled)) {
		if _, ok := files[p]; ok {
			continue
		}
		if err := s.d.Cloud.Delete(ctx, o, p, tokens[p]); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("push delete %s: %w", p, err)
		}
	}
	return nil
}

// selectPhase2 is upstream's selection: at most MaxRawMemoriesForConsolidation
// eligible outputs used or updated within MaxUnusedDays, by usage. Keys are
// chosen first and then read at those exact versions, each source checked
// again; a version that changed meanwhile is not backfilled.
func (s *Service) selectPhase2(ctx context.Context, o kernel.OwnerID) ([]domain.Stage1Output, error) {
	n := s.cfg.MaxRawMemoriesForConsolidation
	cutoff := s.now() - int64(max(s.cfg.MaxUnusedDays, 0))*86400
	var chosen []domain.Stage1Key
	for offset := 0; len(chosen) < n; {
		var keys []domain.Stage1Key
		if err := s.read(ctx, func(r StateRepo) (err error) {
			keys, err = r.SelectKeys(o, cutoff, min(n, 512), offset)
			return err
		}); err != nil {
			return nil, err
		}
		if len(keys) == 0 {
			break
		}
		offset += len(keys)
		for _, k := range keys {
			meta, _, err := s.lookup(ctx, o, k.ThreadID)
			if err != nil {
				return nil, err
			}
			if meta != nil {
				chosen = append(chosen, k)
			}
			if len(chosen) == n {
				break
			}
		}
	}
	out := []domain.Stage1Output{}
	for _, k := range chosen {
		var (
			got domain.Stage1Output
			ok  bool
		)
		if err := s.read(ctx, func(r StateRepo) (err error) {
			got, ok, err = r.Output(o, k)
			return err
		}); err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		meta, _, err := s.lookup(ctx, o, k.ThreadID)
		if err != nil {
			return nil, err
		}
		if meta == nil {
			continue
		}
		got.RolloutPath, got.CWD, got.GitBranch = meta.RolloutPath, meta.CWD, meta.GitBranch
		out = append(out, got)
	}
	slices.SortFunc(out, func(a, b domain.Stage1Output) int { return strings.Compare(a.ThreadID, b.ThreadID) })
	return out, nil
}

// ConsolidateEnded is the end of a consolidation out of retries, in the
// Tx that ends it: the next one waits RetryDelay.
func (s *Service) ConsolidateEnded(_ context.Context, tx store.Tx, payload []byte) error {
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
	return r.DelayPhase2(t.Owner, domain.RetryDelay, s.now())
}
