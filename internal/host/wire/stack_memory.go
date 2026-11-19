package wire

import (
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/data/llm"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	memoryworker "github.com/mochyai/mochy/internal/memory/worker"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// buildMemory builds memory over the stack's stores when cfg turns it on,
// and adds its kinds' end hooks to terminal; off, the stack has none.
func (s *stack) buildMemory(cfg memorydomain.Config, terminal map[workdomain.KindName]workapp.TerminalHook) {
	if !cfg.Enabled {
		return
	}
	s.Memory = memoryapp.New(cfg, memoryapp.Deps{DB: s.DB, Bind: memorydata.Binder(s.DB), Work: s.Queue, Cloud: s.memoryCloud(),
		Sources: memorydata.Sources{View: s.Conv.View}, Models: llm.Models{Router: s.Model.Router, Catalog: s.Model.Models},
		Clock: s.Clock})
	for kind, h := range memoryworker.Terminal(s.Memory) {
		terminal[kind] = h
	}
}
