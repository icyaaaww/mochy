package wire

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
)

// Worker is work's in-process entry; *work/worker.Worker has it.
type Worker interface {
	Start(ctx context.Context)
	Drain(ctx context.Context, grace time.Duration) int
}

// Runtime is an assembled stack: an HTTP listener and the work loops.
// Steps run first on Start, in order (desktop's local-machine
// registration); each must be idempotent.
type Runtime struct {
	listen  string
	handler http.Handler
	work    Worker
	steps   []func(ctx context.Context) error
	release []io.Closer

	drain     chan struct{}
	drainOnce sync.Once
	mu        sync.Mutex
	srv       *http.Server
	addr      string
	served    chan error

	// activeRuns counts the desktop owner's runs that have not ended; nil
	// on a form without a single local owner.
	activeRuns func(context.Context) (int, error)
	// onListen runs once net.Listen binds a port, before serving HTTP or
	// starting workers (updates dynamic :0 loopback preview ports).
	onListen func(port uint16)
	caps     hostdomain.Capabilities
}

var _ app.Runtime = (*Runtime)(nil)

// NewRuntime returns a Runtime whose DrainSignal closes when Drain begins.
func NewRuntime(listen string, h http.Handler, w Worker, steps ...func(ctx context.Context) error) *Runtime {
	return &Runtime{listen: listen, handler: h, work: w, steps: steps, drain: make(chan struct{})}
}

// ActiveRuns is how many of the desktop owner's runs have not ended: the
// desktop's windows keep the system awake while there are any, and ask
// before a quit interrupts them. A form without a single local owner has
// none.
func (r *Runtime) ActiveRuns(ctx context.Context) (int, error) {
	if r.activeRuns == nil {
		return 0, nil
	}
	return r.activeRuns(ctx)
}

// DrainSignal closes when Drain begins; attempts yield at their next
// boundary.
func (r *Runtime) DrainSignal() <-chan struct{} { return r.drain }

func (r *Runtime) Start(ctx context.Context) error {
	for _, s := range r.steps {
		if err := s(ctx); err != nil {
			return err
		}
	}
	ln, err := net.Listen("tcp", r.listen)
	if err != nil {
		return err
	}
	if r.onListen != nil {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.Port > 0 {
			r.onListen(uint16(tcpAddr.Port))
		}
	}
	srv := &http.Server{Handler: r.handler, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	r.mu.Lock()
	r.srv, r.addr, r.served = srv, ln.Addr().String(), served
	r.mu.Unlock()
	// The loops outlive Start's ctx: Drain stops them.
	r.work.Start(context.WithoutCancel(ctx))
	return nil
}

// Drain lets attempts yield until ctx's deadline, then shuts the listener
// down, forcing open streams closed at the deadline.
func (r *Runtime) Drain(ctx context.Context) error {
	r.drainOnce.Do(func() { close(r.drain) })
	grace := 20 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		grace = time.Until(dl)
	}
	r.work.Drain(ctx, grace)
	r.mu.Lock()
	srv := r.srv
	r.mu.Unlock()
	if srv == nil {
		return nil
	}
	if err := srv.Shutdown(ctx); err != nil {
		return errors.Join(err, srv.Close())
	}
	return nil
}

// Close releases the listener, then the providers the stack opened; it
// does not close the store.
func (r *Runtime) Close() error {
	r.mu.Lock()
	srv, served, release := r.srv, r.served, r.release
	r.srv, r.release = nil, nil
	r.mu.Unlock()
	var err error
	if srv != nil {
		err = srv.Close()
		if s := <-served; !errors.Is(s, http.ErrServerClosed) {
			err = errors.Join(err, s)
		}
	}
	for _, c := range release {
		err = errors.Join(err, c.Close())
	}
	return err
}

func (r *Runtime) Handler() http.Handler { return r.handler }

func (r *Runtime) Capabilities() hostdomain.Capabilities { return r.caps }

// Addr is the bound address, valid after Start.
func (r *Runtime) Addr() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.addr
}
