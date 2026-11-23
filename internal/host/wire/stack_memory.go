package wire

import (
	"fmt"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/data/llm"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	memoryworker "github.com/mochyai/mochy/internal/memory/worker"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// buildMemory builds memory over the stack's stores when cfg turns it on,
// and adds its kinds' end hooks to terminal; off, the stack has none. When
// localDir is non-empty, memory files live directly in localDir (allowed only
// on single-tenant local identity) instead of in cloud space.
func (s *stack) buildMemory(plan hostdomain.DeploymentPlan, cfg memorydomain.Config, localDir string, terminal map[workdomain.KindName]workapp.TerminalHook) error {
	if !cfg.Enabled {
		return nil
	}
	var store memoryapp.Cloud
	if localDir != "" {
		if plan.Authenticates() {
			return fmt.Errorf("wire: local memory directory %q requires single-tenant local identity", localDir)
		}
		local, err := memorydata.NewLocal(localDir)
		if err != nil {
			return err
		}
		store = local
	} else {
		store = s.memoryCloud()
	}
	s.Memory = memoryapp.New(cfg, memoryapp.Deps{
		DB:      s.DB,
		Bind:    memorydata.Binder(s.DB),
		Work:    s.Queue,
		Cloud:   store,
		Sources: memorydata.Sources{View: s.Conv.View},
		Models:  llm.Models{Router: s.Model.Router, Catalog: s.Model.Models},
		Clock:   s.Clock,
	})
	for kind, h := range memoryworker.Terminal(s.Memory) {
		terminal[kind] = h
	}
	return nil
}
