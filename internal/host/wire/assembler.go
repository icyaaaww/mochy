package wire

import (
	"context"
	"fmt"
	"io"

	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/host/httpapi"
	"github.com/mochyai/mochy/internal/identity"
	identityapp "github.com/mochyai/mochy/internal/identity/app"
	identitydata "github.com/mochyai/mochy/internal/identity/data"
	"github.com/mochyai/mochy/internal/identity/httpmw"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	machineexec "github.com/mochyai/mochy/internal/machine/execenv"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workworker "github.com/mochyai/mochy/internal/work/worker"
)

// Assembler builds the production stack. Its inputs are fixed at New, so
// two Assembles on the same store build equivalent stacks.
type Assembler struct {
	cat  app.ProviderCatalog
	inst app.InstallIDSource
	rks  app.RootKeyStore
	opt  Options
}

var _ app.Assembler = (*Assembler)(nil)

// New returns the Assembler; inst is used only by desktop and rks only by
// a single-process form.
func New(cat app.ProviderCatalog, inst app.InstallIDSource, rks app.RootKeyStore, opt Options) *Assembler {
	return &Assembler{cat: cat, inst: inst, rks: rks, opt: opt}
}

func (a *Assembler) Migrations() []store.Migrations { return Migrations() }

// Assemble builds the stack on db; it claims no work. Only Runtime.Start
// brings it up. ready is the process's readiness.
func (a *Assembler) Assemble(ctx context.Context, plan hostdomain.DeploymentPlan, db store.DB, ready func() app.Readiness) (app.Runtime, error) {
	desktop := plan.Form == hostdomain.FormDesktop
	if desktop && a.opt.LocalMachine == nil {
		return nil, fmt.Errorf("%w: desktop local machine", app.ErrProviderNotLinked)
	}
	root, err := RootKey(plan.Cfg.RootKey, plan.SingleProcess, a.rks)
	if err != nil {
		return nil, err
	}
	keys, err := DeriveKeys(root)
	if err != nil {
		return nil, err
	}
	s, err := buildStack(ctx, db, keys, plan, a.cat, a.opt)
	if err != nil {
		return nil, err
	}
	idp, err := a.identity(plan, db, s.Profiles, s.Clock)
	if err == nil && desktop && idp.Local == nil {
		err = fmt.Errorf("%w: desktop identity has no local subject", app.ErrProviderNotLinked)
	}
	if err != nil {
		s.releaseBlob()
		return nil, err
	}
	ReportKeyring(ctx, s.Model.Keyring)
	if err := RegisterKinds(s.Kinds, s.Jobs, nil); err != nil {
		s.releaseBlob()
		return nil, err
	}
	ids := identityapp.NewService(identityapp.Config{
		Accounts: identitydata.NewAccounts(db),
		Sessions: identitydata.NewSessions(db),
		Feed:     db.Hints(),
		Clock:    s.Clock,
		Admins:   idp.Admins,
	})
	l := &loops{work: s.worker(db), stack: s, watch: ids.WatchRevocations}
	caps := hostdomain.DeriveCapabilities(plan, hostdomain.Optional{
		WebSearch:  a.opt.Web.Search != nil,
		CloudSpace: !a.opt.DisableCloudSpace,
		Memory:     s.Memory != nil,
	})
	// A starting process restarts the pending questions' away clocks
	// before it serves when no other process was serving: that gap is not
	// the user's time.
	steps := []func(context.Context) error{s.Questions.RestartAwayClocks}
	if desktop {
		steps = append(steps, a.localMachineStep(l, s, ids, *idp.Local))
	}
	rt := NewRuntime(plan.Cfg.Listen, nil, l, steps...)
	rt.caps = caps
	rt.release = append(rt.release, s.closers()...)
	if desktop {
		rt.activeRuns = localRuns(s, ids, *idp.Local)
	}
	rest, stream := s.nativeMuxes()
	rt.handler = httpapi.New(httpapi.Config{
		Ready:        ready,
		Caps:         func() hostdomain.Capabilities { return caps },
		Identity:     idp.Provider,
		Rest:         httpmw.Middleware(idp.Provider, ids),
		Stream:       httpmw.StreamMiddleware(idp.Provider, ids),
		Account:      idp.Account,
		TimeZone:     idp.TimeZone,
		NativeRest:   rest,
		NativeStream: stream,
		API:          s.compatAPI(drainingOf(ready)),
		Daemon:       s.Machine.Daemon,
		Blob:         s.Files.Blob.Handler,
		Signed:       s.filesSigned(),
		Version:      a.opt.Version,
		Frontend:     a.opt.Frontend,
		Drain:        rt.DrainSignal(),
	})
	return rt, nil
}

// localMachineStep resolves desktop's owner, reads the install id and
// opens the local machine link; once open, a later Start skips it.
func (a *Assembler) localMachineStep(l *loops, s *stack, ids *identityapp.Service, ext identity.External) func(context.Context) error {
	return func(ctx context.Context) error {
		return l.connect(ctx, func(ctx context.Context) (io.Closer, error) {
			p, err := ids.Resolve(ctx, ext)
			if err != nil {
				return nil, err
			}
			install, err := a.inst.InstallID()
			if err != nil {
				return nil, err
			}
			if s.Memory != nil {
				mid := machinedomain.LocalMachineID(p.Owner, machinedomain.InstallID(install))
				s.Memory.SetLocalWorldPrefix(machineexec.LocalWorldKeyPrefix(p.Owner, mid))
			}
			return a.opt.LocalMachine(ctx, s.Machine.Service, p.Owner, install)
		})
	}
}

// localRuns counts the runs of desktop's owner that have not ended.
func localRuns(s *stack, ids *identityapp.Service, ext identity.External) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		p, err := ids.Resolve(ctx, ext)
		if err != nil {
			return 0, err
		}
		rs, err := s.Queries.ListActiveRuns(ctx, p, nil)
		return len(rs), err
	}
}

// worker is work's loops over the stack's work store.
func (s *stack) worker(db store.DB) *workworker.Worker {
	return workworker.New(workworker.Config{Items: s.Work, Hints: db.Hints(), Clock: s.Clock,
		Kinds: s.Kinds, Process: s.WorkProc})
}

// localClaim is work's local claim on the worker's Process: run's
// admission runs a new run's first attempt with it, the loop claims the
// item of a call gone to the background in this process's memory.
func (s *stack) localClaim() workapp.ClaimLocal {
	return workapp.ClaimLocal{Items: s.Work, Clock: s.Clock, Kinds: s.Kinds, Process: s.WorkProc,
		Attempt: workapp.RunAttempt{Items: s.Work, Clock: s.Clock, Process: s.WorkProc}}
}

// workOptions are work's options; the End that closes an attempt gets the
// old write bound. The liveness rhythm is the store's (D-r2-1).
func workOptions() workapp.Options {
	return workapp.Options{EndTimeout: hostdomain.WriteTimeout}
}
