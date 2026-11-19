package app

import (
	"context"
	"errors"
	"io/fs"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The access paragraphs that follow the verbatim read path: upstream's
// memory root is a local directory, this one is in the cloud space, so
// the model is told where it is and how to reach it.
const (
	cloudMapping = "The memory root is in your user cloud space at .agents/memories/. The path /cloud/.agents/memories/ names its local materialization, not the current working directory. Use cloud_pull with path=.agents/memories/ and dest=/cloud/.agents/memories before reading local files. After an explicit memory update, upload only the new note with cloud_push to .agents/memories/extensions/ad_hoc/notes/<filename>; do not upload generated memory files or .git."
	toolsMapping = "The memory root is your user cloud directory .agents/memories/. Use the memory list, read and search tools with paths relative to that root, and the memory ad-hoc note tool for explicit memory updates. These tools access the cloud files directly."
)

// Instructions are the memory context of a run as system instructions,
// prepended to every model request of it and never written to history, as
// the old system prepended its memory fragments. The run's first attempt
// reads the owner's switch once and records the run's use; every later
// attempt, a resumed one included, gets that record, so a run never gains
// or loses memory midway. The session's context is pinned at its first
// run, so every run of the session is shown the same text. Both writes are
// idempotent: an attempt that died before them leaves the next to make
// them.
func (s *Service) Instructions(ctx context.Context, req inject.Req) ([]string, error) {
	use, err := s.useOf(ctx, req)
	if err != nil {
		return nil, err
	}
	return use.Fragments, nil
}

// RunUse is the recorded use of run, the zero use when none is recorded.
func (s *Service) RunUse(ctx context.Context, run kernel.RunID) (RunUse, error) {
	var u RunUse
	err := s.read(ctx, func(r StateRepo) (err error) {
		u, _, err = r.Run(run)
		return err
	})
	return u, err
}

func (s *Service) useOf(ctx context.Context, req inject.Req) (RunUse, error) {
	var (
		u      RunUse
		found  bool
		on     bool
		thread Thread
		known  bool
	)
	err := s.tx.do(ctx, func(r Repos) (err error) {
		if u, found, err = r.State.Run(req.Run); err != nil || found {
			return err
		}
		st, _, err := r.Settings.Get(ctx, req.Owner)
		if err != nil {
			return err
		}
		on = st.Enabled()
		thread, known, err = r.State.Thread(req.Owner, req.Branch)
		return err
	})
	if err != nil || found {
		return u, err
	}
	if !known {
		if thread, err = s.newThread(ctx, req); err != nil {
			return RunUse{}, err
		}
	}
	if on {
		u = RunUse{Context: s.cfg.UseMemories, Generate: thread.Mode == ModeEnabled && !thread.Delegate,
			Tools: s.cfg.UseMemories && s.cfg.DedicatedTools}
	}
	if u.Context {
		thread = s.pin(ctx, req, thread)
		u.Fragments = thread.Context
	}
	err = s.tx.do(ctx, func(r Repos) (err error) {
		u, err = r.State.SaveRun(req.Run, req.Owner, u)
		return err
	})
	return u, err
}

// newThread adds the session's row: a fork takes its parent's mode and
// pinned context, any other session the deployment's mode for new ones.
func (s *Service) newThread(ctx context.Context, req inject.Req) (Thread, error) {
	l, err := s.d.Sources.Lineage(ctx, req.Owner, req.Tree, req.Branch)
	if err != nil {
		return Thread{}, err
	}
	t := Thread{Owner: req.Owner, Branch: req.Branch, Mode: s.newMode(), Delegate: l.Delegate}
	err = s.tx.do(ctx, func(r Repos) error {
		if l.Parent != "" && !l.Delegate {
			p, ok, err := r.State.Thread(req.Owner, l.Parent)
			if err != nil {
				return err
			}
			if ok {
				t.Mode, t.Context = p.Mode, p.Context
			}
		}
		t, err = r.State.AddThread(t)
		return err
	})
	return t, err
}

// pin fixes the session's context at its first run: the summary's read
// path, or none when there is no summary. A failed read pins nothing, so
// a later run reads again; the run itself goes without.
func (s *Service) pin(ctx context.Context, req inject.Req, t Thread) Thread {
	if t.Context != nil {
		return t
	}
	fragments, err := s.context(ctx, req.Owner)
	if err != nil {
		s.d.Log.WarnContext(ctx, "memory: read summary", "owner", req.Owner, "err", err)
		return t
	}
	err = s.tx.do(ctx, func(r Repos) (err error) {
		t, err = r.State.PinContext(req.Owner, req.Branch, fragments)
		return err
	})
	if err != nil {
		s.d.Log.WarnContext(ctx, "memory: pin context", "owner", req.Owner, "err", err)
	}
	return t
}

// context renders the read path from the owner's summary; a missing
// summary is no context.
func (s *Service) context(ctx context.Context, o kernel.OwnerID) ([]string, error) {
	data, _, err := s.d.Cloud.Read(ctx, o, domain.SummaryFile)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	fragments := domain.ReadContext(string(data), "/cloud/"+domain.CloudRoot)
	if len(fragments) == 0 {
		return []string{}, nil
	}
	mapping := cloudMapping
	if s.cfg.DedicatedTools {
		mapping = toolsMapping
	}
	return append(fragments, mapping), nil
}

// OnRunEnded is memory's reaction at run's "run ended" registration point:
// a user run, or a wake run, whose turn its delivered input decides, is a
// user's new turn; the run's model is its configured one.
func (s *Service) OnRunEnded(ctx context.Context, tx store.Tx, e rundomain.RunEnded) error {
	return s.RunEnded(ctx, tx, Ended{Run: e.Run, Owner: e.Owner, Branch: e.Branch, Model: e.Model,
		Starts: e.Kind == rundomain.KindUser || e.Kind == rundomain.KindWake, Wake: e.Kind == rundomain.KindWake})
}

// Ended is a run's end as memory reads it. Starts says the run may be a
// user's new turn; a wake run's turn is decided by its delivered input.
type Ended struct {
	Run    kernel.RunID
	Owner  kernel.OwnerID
	Branch kernel.BranchID
	Model  string
	Starts bool
	Wake   bool
}

// RunEnded queues memory.generate keyed by the run when the run started a
// user's turn and its use generates. With disable_on_external_context
// every run's end is queued, so the external content it took in is found.
// It snapshots the owner's epoch without locking and writes only the work
// item in tx.
func (s *Service) RunEnded(ctx context.Context, tx store.Tx, e Ended) error {
	r := s.d.Bind(tx).State
	u, _, err := r.Run(e.Run)
	if err != nil {
		return err
	}
	generate := e.Starts && u.Generate
	if !generate && !s.cfg.DisableOnExternalContext {
		return nil
	}
	epoch, err := r.Epoch(e.Owner)
	if err != nil {
		return err
	}
	t := Task{Owner: e.Owner, Epoch: epoch, Branch: e.Branch, Run: e.Run, Model: e.Model, Generate: generate, Wake: e.Wake}
	return s.enqueue(ctx, tx, KindGenerate, workdomain.DedupeKey(e.Run), t, s.d.Clock.Now())
}
