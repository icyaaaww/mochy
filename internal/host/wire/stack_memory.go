package wire

import (
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/execenv"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	memoryworker "github.com/mochyai/mochy/internal/memory/worker"
	runapp "github.com/mochyai/mochy/internal/run/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// buildMemory builds Memory v2 over the stack's stores when cfg turns it on,
// and adds its terminal hooks to terminal; off, the stack has none. When
// localDir is non-empty, memory files live directly in localDir (allowed only
// on single-tenant local identity) and maintenance runs bind a confined os.Root
// world fenced by reset_epoch.
func (s *stack) buildMemory(plan hostdomain.DeploymentPlan, cfg memorydomain.Config, localDir string, terminal map[workdomain.KindName]workapp.TerminalHook) error {
	if !cfg.Enabled {
		return nil
	}
	var (
		memRoot    memoryapp.Cloud
		localWorld execenv.World
	)
	if localDir != "" {
		if plan.Authenticates() {
			return fmt.Errorf("wire: local memory directory %q requires single-tenant local identity", localDir)
		}
		local, err := memorydata.NewLocal(localDir)
		if err != nil {
			return err
		}
		mw, err := execenv.NewRootWorld(localDir)
		if err != nil {
			return err
		}
		memRoot, localWorld = local, mw
	} else {
		memRoot = s.memoryCloud()
	}
	// Vector pre-recall is intentionally deferred (TODO on memory/domain.VectorIndex).
	var vectors memorydomain.VectorIndex = memorydomain.NoopVectorIndex{}
	sessionReads := runapp.SessionReads{
		DB:           s.DB,
		Exec:         s.Exec,
		Inbox:        s.InboxSvc,
		Activity:     actapp.NewGetSessions(s.Activity.SessionEntries),
		Conversation: s.Conv,
	}
	s.Memory = memoryapp.New(cfg, memoryapp.Deps{
		DB:           s.DB,
		Bind:         memorydata.Binder(s.DB),
		BindRead:     memorydata.ReadBinder(s.DB),
		Work:         s.Queue,
		Cloud:        memRoot,
		LocalWorld:   localWorld,
		Vectors:      vectors,
		Conv:         s.Conv,
		Models:       s.Model.Models,
		Runs:         s.Runs,
		Sessions:     &sessionReads,
		Exec:         s.Exec,
		DeleteBranch: &s.deleteBranch.Tx,
		Clock:        s.Clock,
	})
	for kind, h := range memoryworker.Terminal(s.Memory) {
		terminal[kind] = h
	}
	return nil
}
