package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The access paragraphs that follow the verbatim read path: upstream's
// memory root is a local directory; when backed by cloud space or dedicated
// tools, the model is told where it is and how to reach it.
const (
	cloudMapping      = "The memory root is in your user cloud space at .agents/memories/. The path /cloud/.agents/memories/ names its local materialization, not the current working directory. Use cloud_pull with path=.agents/memories/ and dest=/cloud/.agents/memories before reading local files. After an explicit memory update, upload only the new note with cloud_push to .agents/memories/extensions/ad_hoc/notes/<filename>; do not upload generated memory files or .git."
	toolsMapping      = "The memory root is your user cloud directory .agents/memories/. Use the memory list, read and search tools with paths relative to that root, and the memory ad-hoc note tool for explicit memory updates. These tools access the cloud files directly."
	localToolsMapping = "The memory root is the local directory %s. Use the memory list, read and search tools with paths relative to that root, and the memory ad-hoc note tool for explicit memory updates. These tools access the local files directly."
)

var _ inject.EpochContributor = (*Service)(nil)

// ContributeEpoch returns the memory system fragments to pin into a newly
// opened ContextEpoch (a branch's first turn, after compaction, or on a
// Re-bake). It ensures the branch's memory_threads row exists for extraction
// and taint gating (inheriting Mode from parent lineage on non-delegated
// forks) without writing memory_threads.context or memory_runs.
func (s *Service) ContributeEpoch(ctx context.Context, req inject.EpochReq) ([]string, error) {
	var (
		on    bool
		known bool
	)
	err := s.tx.do(ctx, func(r Repos) error {
		on, known = false, false
		st, _, err := r.Settings.Get(ctx, req.Owner)
		if err != nil {
			return err
		}
		on = st.Enabled()
		_, known, err = r.State.Thread(req.Owner, req.Branch)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !known {
		if _, err := s.ensureThread(ctx, req.Owner, req.Tree, req.Branch); err != nil {
			return nil, err
		}
	}
	if !on || !s.cfg.UseMemories {
		return nil, nil
	}
	return s.context(ctx, req.Owner, req.HasCloudSpace)
}

// ToolsAllowed reports whether owner's runs may call the dedicated memories.*
// tools right now: the deployment enables UseMemories and DedicatedTools, and
// the owner's memory switch is on.
func (s *Service) ToolsAllowed(ctx context.Context, owner kernel.OwnerID) (bool, error) {
	if !s.cfg.UseMemories || !s.cfg.DedicatedTools {
		return false, nil
	}
	var enabled bool
	err := s.tx.do(ctx, func(r Repos) error {
		enabled = false
		st, _, err := r.Settings.Get(ctx, owner)
		if err != nil {
			return err
		}
		enabled = st.Enabled()
		return nil
	})
	return enabled, err
}

// ensureThread adds the session's memory_threads row when absent: a
// non-delegated fork inherits its nearest recorded non-delegate ancestor's
// mode, while any other session takes the deployment's mode for new ones. It
// never writes memory_threads.context.
func (s *Service) ensureThread(ctx context.Context, owner kernel.OwnerID, tree kernel.TreeID, branch kernel.BranchID) (Thread, error) {
	l, err := s.d.Sources.Lineage(ctx, owner, tree, branch)
	if err != nil {
		return Thread{}, err
	}
	var out Thread
	err = s.tx.do(ctx, func(r Repos) error {
		out = Thread{}
		mode := s.newMode()
		if !l.Delegate {
			for _, anc := range l.Ancestors {
				p, ok, err := r.State.Thread(owner, anc)
				if err != nil {
					return err
				}
				if ok {
					mode = p.Mode
					break
				}
			}
		}
		var addErr error
		out, addErr = r.State.AddThread(Thread{Owner: owner, Branch: branch, Mode: mode, Delegate: l.Delegate})
		return addErr
	})
	return out, err
}

// context renders the read path from the owner's summary; a missing summary is
// no context. When Cloud.LocalRoot is non-empty, base_path is that local path
// directly and cloud_pull/cloud_push guidance is never emitted. Otherwise
// access guidance uses toolsMapping whenever DedicatedTools is on, cloudMapping
// only when a cloud space is available, and omits cloud_pull/cloud_push
// guidance otherwise.
func (s *Service) context(ctx context.Context, o kernel.OwnerID, hasCloudSpace bool) ([]string, error) {
	data, _, err := s.d.Cloud.Read(ctx, o, domain.SummaryFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	localRoot := s.d.Cloud.LocalRoot()
	basePath := "/cloud/" + domain.CloudRoot
	if localRoot != "" {
		basePath = localRoot
	}
	fragments := domain.ReadContext(string(data), basePath)
	if len(fragments) == 0 {
		return nil, nil
	}
	switch {
	case s.cfg.DedicatedTools && localRoot != "":
		return append(fragments, fmt.Sprintf(localToolsMapping, localRoot)), nil
	case s.cfg.DedicatedTools:
		return append(fragments, toolsMapping), nil
	case localRoot != "":
		return fragments, nil
	case hasCloudSpace:
		return append(fragments, cloudMapping), nil
	default:
		return fragments, nil
	}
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
// user's turn, memory is enabled, and the branch is eligible (or has no
// memory_threads row yet, e.g. an uncompacted child fork whose lineage the
// memory.generate worker resolves). With disable_on_external_context every
// run's end is queued, so the external content it took in is found. It
// snapshots the owner's epoch without locking and writes only the work item
// in tx.
func (s *Service) RunEnded(ctx context.Context, tx store.Tx, e Ended) error {
	repos := s.d.Bind(tx)
	var generate bool
	if e.Starts {
		st, _, err := repos.Settings.Get(ctx, e.Owner)
		if err != nil {
			return err
		}
		if st.Enabled() {
			th, known, err := repos.State.Thread(e.Owner, e.Branch)
			if err != nil {
				return err
			}
			generate = !known || (th.Mode == ModeEnabled && !th.Delegate)
		}
	}
	if !generate && !s.cfg.DisableOnExternalContext {
		return nil
	}
	epoch, err := repos.State.Epoch(e.Owner)
	if err != nil {
		return err
	}
	t := Task{Owner: e.Owner, Epoch: epoch, Branch: e.Branch, Run: e.Run, Model: e.Model, Generate: generate, Wake: e.Wake}
	return s.enqueue(ctx, tx, KindGenerate, workdomain.DedupeKey(e.Run), t, s.d.Clock.Now())
}
