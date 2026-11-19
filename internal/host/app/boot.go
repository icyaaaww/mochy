package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
)

// BootInput is the boot request. LaunchToken is non-zero only on desktop.
type BootInput struct {
	Bin         domain.Binary
	Cfg         domain.RawConfig
	Opt         domain.Optional
	LaunchToken kernel.Secret
}

// Running is a booted process. Its resources are released by Drain.
type Running struct {
	Proc *ProcessHolder
	Caps domain.Capabilities
	RT   Runtime
	DB   store.DB
}

// GetCapabilities returns the capabilities derived at boot.
func (r *Running) GetCapabilities() domain.Capabilities { return r.Caps }

// Boot runs the boot steps in strict order; there is no half-booted state.
// It owns everything it opens until it hands it over on success.
type Boot struct {
	cat  ProviderCatalog
	asm  Assembler
	clk  kernel.Clock
	proc *ProcessHolder
}

func NewBoot(cat ProviderCatalog, asm Assembler, clk kernel.Clock) *Boot {
	return &Boot{cat: cat, asm: asm, clk: clk, proc: newProcessHolder()}
}

// Process is the holder Drain and readiness use; it exists before Run so a
// signal during boot can drain it.
func (b *Boot) Process() *ProcessHolder { return b.proc }

// Run boots once. On failure, or when a drain began meanwhile, it releases
// what it opened in reverse order, stops the process (boot-failed or
// drained) and closes Done; a drain during boot yields ErrBootInterrupted.
func (b *Boot) Run(parent context.Context, in BootInput) (*Running, error) {
	ctx := b.proc.bootCtx(parent)
	plan, err := domain.Plan(in.Bin, in.Cfg)
	if err == nil {
		err = b.cat.Check(plan)
	}
	if err == nil && plan.Form == domain.FormDesktop && in.LaunchToken.Reveal() == "" {
		err = fmt.Errorf("%w: desktop launch token", domain.ErrMissingConfig)
	}
	if err == nil {
		err = b.proc.boot(plan)
	}
	if err != nil || b.proc.draining() {
		return nil, b.abort(err, nil, nil)
	}

	var newBus hintbus.New
	if mk := b.cat.Bus[plan.Hints]; mk != nil {
		newBus, err = mk(plan.Cfg)
	}
	var db store.DB
	if err == nil {
		db, err = b.cat.Store[plan.Engine](newBus)(ctx, plan.StoreDSN(), b.asm.Migrations())
	}
	if err != nil || b.proc.draining() {
		return nil, b.abort(err, nil, db)
	}
	rt, err := b.asm.Assemble(ctx, plan, db, b.proc.CheckReadiness)
	if err != nil || b.proc.draining() {
		return nil, b.abort(err, rt, db)
	}
	caps := domain.DeriveCapabilities(plan, in.Opt)
	if err := rt.Start(ctx); err != nil || b.proc.draining() {
		return nil, b.abort(err, rt, db)
	}
	if err := b.proc.markServing(rt, db); err != nil {
		return nil, b.abort(err, rt, db)
	}
	return &Running{Proc: b.proc, Caps: caps, RT: rt, DB: db}, nil
}

// abort releases rt and db in reverse order, then stops the process.
func (b *Boot) abort(cause error, rt Runtime, db store.DB) error {
	_, _, deadline := b.proc.handedOver()
	if deadline.IsZero() {
		deadline = b.clk.Now().Add(b.proc.drainGrace())
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline.Sub(b.clk.Now()))
	defer cancel()
	errs := []error{release(ctx, rt, db)}
	if b.proc.stopBoot() == domain.StopDrained {
		cause = interrupted(cause)
	}
	return errors.Join(append([]error{cause}, errs...)...)
}

// interrupted marks a boot ended by a drain; a step failing then is most
// likely the cancelled boot ctx.
func interrupted(cause error) error {
	if cause == nil || errors.Is(cause, domain.ErrInvalidTransition) {
		return ErrBootInterrupted
	}
	return fmt.Errorf("%w: %w", ErrBootInterrupted, cause)
}
