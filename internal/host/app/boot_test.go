package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

func TestBootServes(t *testing.T) {
	tests := []struct {
		name   string
		in     BootInput
		engine domain.EngineKind
		calls  []string
		bus    bool
	}{
		{"desktop", desktopInput(), domain.EngineSQLite,
			[]string{"Store", "Assemble", "rt.Start"}, false},
		{"single sqlite", singleInput("sqlite:///s/state.db"), domain.EngineSQLite,
			[]string{"Store", "Assemble", "rt.Start"}, false},
		{"single pg", singleInput("postgres://u@h/db"), domain.EnginePG,
			[]string{"Store", "Assemble", "rt.Start"}, false},
		// The configured hint bus is built from the config and handed to
		// the store; without one the store keeps the engine's own.
		{"single pg on redis", redisInput("postgres://u@h/db"), domain.EnginePG,
			[]string{"Bus " + redisURL, "Store", "Assemble", "rt.Start"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			b := h.boot()
			if r := b.Process().CheckReadiness(); r.Ready || r.State != "booting" {
				t.Fatalf("before boot: %+v", r)
			}
			run, err := b.Run(context.Background(), tt.in)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := h.rec.list(); !slices.Equal(got, tt.calls) {
				t.Fatalf("calls = %v, want %v", got, tt.calls)
			}
			if h.gotDSN != h.asm.plan.StoreDSN() || !strings.HasPrefix(h.gotDSN, tt.in.Cfg.DSN) ||
				h.gotMigs != 1 || h.asm.plan.Engine != tt.engine {
				t.Fatalf("store got dsn %q migs %d, plan engine %s", h.gotDSN, h.gotMigs, h.asm.plan.Engine)
			}
			if h.gotBus != tt.bus {
				t.Fatalf("store got a bus constructor %v, want %v", h.gotBus, tt.bus)
			}
			if r := run.Proc.CheckReadiness(); !r.Ready || r.State != "serving" {
				t.Fatalf("after boot: %+v", r)
			}
			if run.RT != h.rt || run.DB != h.db {
				t.Fatal("Running does not hold the opened runtime and store")
			}
			c := run.GetCapabilities()
			if c.Form != h.asm.plan.Form || c.Identity != "local" || c.BlobPublicURL {
				t.Fatalf("caps = %+v", c)
			}
		})
	}
}

func TestBootFails(t *testing.T) {
	errAsm, errStart, errBus := errors.New("assemble"), errors.New("start"), errors.New("bus")
	tests := []struct {
		name    string
		setup   func(h *harness)
		in      BootInput
		wantErr error
		calls   []string
	}{
		{"plan rejected", nil, singleInput("mysql://h"), domain.ErrUnknownDSNScheme, nil},
		{"form not in binary", nil, BootInput{Bin: domain.BinaryServer, Cfg: desktopInput().Cfg}, domain.ErrFormNotInBinary, nil},
		{"store not linked", func(h *harness) { delete(h.cat.Store, domain.EnginePG) },
			singleInput("postgres://h/db"), ErrProviderNotLinked, nil},
		{"blob not linked", func(h *harness) { h.cat.Blob = nil }, desktopInput(), ErrProviderNotLinked, nil},
		{"hint bus not linked", func(h *harness) { h.cat.Bus = nil }, redisInput("postgres://h/db"), ErrProviderNotLinked, nil},
		{"hint bus on sqlite", nil, redisInput("sqlite:///s/state.db"), domain.ErrAxisProviderNotAllowed, nil},
		{"hint bus refused", func(h *harness) { h.busEr = errBus }, redisInput("postgres://h/db"), errBus,
			[]string{"Bus " + redisURL}},
		{"identity not linked", func(h *harness) { h.cat.Identity = nil }, desktopInput(), ErrProviderNotLinked, nil},
		{"sandbox not linked", func(h *harness) { h.cat.Exec = nil }, sandboxInput(), ErrProviderNotLinked, nil},
		{"desktop without launch token", nil,
			BootInput{Bin: domain.BinaryDesktop, Cfg: desktopInput().Cfg}, domain.ErrMissingConfig, nil},
		{"state dir locked", func(h *harness) { h.storeEr = store.ErrLocked }, desktopInput(), store.ErrLocked,
			[]string{"Store"}},
		{"assemble fails", func(h *harness) { h.asm.err = errAsm }, desktopInput(), errAsm,
			[]string{"Store", "Assemble", "db.Retire", "db.Close"}},
		{"start fails", func(h *harness) { h.rt.startErr = errStart }, desktopInput(), errStart,
			[]string{"Store", "Assemble", "rt.Start", "rt.Drain", "db.Retire", "rt.Close", "db.Close"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			if tt.setup != nil {
				tt.setup(h)
			}
			b := h.boot()
			run, err := b.Run(context.Background(), tt.in)
			if run != nil || !errors.Is(err, tt.wantErr) {
				t.Fatalf("Run = %v, %v; want nil, %v", run, err, tt.wantErr)
			}
			if errors.Is(err, ErrBootInterrupted) {
				t.Fatalf("plain failure reported as interrupted: %v", err)
			}
			if got := h.rec.list(); !slices.Equal(got, tt.calls) {
				t.Fatalf("calls = %v, want %v", got, tt.calls)
			}
			assertStopped(t, b.Process(), domain.StopBootFailed)
		})
	}
}

func assertStopped(t *testing.T, p *ProcessHolder, want domain.StopReason) {
	t.Helper()
	select {
	case <-p.Done():
	default:
		t.Fatal("Done not closed")
	}
	if r := p.CheckReadiness(); r.Ready || r.State != "stopped" || p.Reason() != want {
		t.Fatalf("readiness %+v reason %q, want stopped %q", r, p.Reason(), want)
	}
}

func TestBootTwiceRejected(t *testing.T) {
	h := newHarness()
	b := h.boot()
	if _, err := b.Run(context.Background(), desktopInput()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Run(context.Background(), desktopInput()); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("second Run = %v, want ErrInvalidTransition", err)
	}
	if r := b.Process().CheckReadiness(); !r.Ready {
		t.Fatalf("second Run disturbed the serving process: %+v", r)
	}
}

var _ kernel.Clock = (*fakeClock)(nil)

// A database ahead of this binary is reported and leaves the process
// ready: the previous release rolled back onto it must pass the
// readiness gate. None is an empty list, not a missing one.
func TestReadinessReportsSchemaAhead(t *testing.T) {
	h := newHarness()
	run, err := h.boot().Run(context.Background(), singleInput("postgres://u@h/db"))
	if err != nil {
		t.Fatal(err)
	}
	if r := run.Proc.CheckReadiness(); !r.Ready || r.SchemaAhead == nil || len(r.SchemaAhead) != 0 {
		t.Fatalf("level schema: %+v", r)
	}
	ahead := []store.SchemaAhead{{Component: "run", Applied: 9, Known: 8}}
	h.db.ahead = ahead
	if r := run.Proc.CheckReadiness(); !r.Ready || !slices.Equal(r.SchemaAhead, ahead) {
		t.Fatalf("schema ahead: %+v, want ready with %+v", r, ahead)
	}
}

// A serving process whose store identity is not alive (it self-stopped
// after renewals failed for 2/3 of the liveness TTL) is not
// ready, and is ready again once the store re-registered. The state stays
// serving: it is not draining.
func TestReadinessFollowsStoreLiveness(t *testing.T) {
	h := newHarness()
	run, err := h.boot().Run(context.Background(), singleInput("postgres://u@h/db"))
	if err != nil {
		t.Fatal(err)
	}
	if r := run.Proc.CheckReadiness(); !r.Ready || !r.StoreAlive {
		t.Fatalf("serving with a live store: %+v", r)
	}
	h.db.dead.Store(true)
	if r := run.Proc.CheckReadiness(); r.Ready || r.StoreAlive || r.State != "serving" {
		t.Fatalf("serving with a stopped store identity: %+v, want not ready in state serving", r)
	}
	h.db.dead.Store(false)
	if r := run.Proc.CheckReadiness(); !r.Ready || !r.StoreAlive {
		t.Fatalf("after the store re-registered: %+v", r)
	}
}
