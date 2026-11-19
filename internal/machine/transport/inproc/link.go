package inproc

import (
	"context"
	"errors"
	"runtime"
	"sync"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

// Capabilities are what the desktop's own host announces; it relays no
// model request: the server sends those itself.
func Capabilities() domain.Capabilities {
	return domain.Capabilities{Exec: true, FS: true, Process: true, OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// Link is one in-process connection a Service holds for the machine.
type Link struct {
	svc   *app.Service
	c     *conn
	id    kernel.MachineID
	epoch domain.Epoch
	held  chan error

	once     sync.Once
	closeErr error
}

// Start registers the desktop's own host as a local machine of owner and
// connects it to svc through x.
func Start(ctx context.Context, svc *app.Service, x *hostexec.Executor, owner kernel.OwnerID, install domain.InstallID, meta domain.Metadata) (*Link, error) {
	id, err := svc.RegisterLocal(ctx, owner, install, meta)
	if err != nil {
		return nil, err
	}
	return Dial(ctx, svc, x, id)
}

// Dial connects x to svc as machine id, like a daemon connecting to one
// server process: svc becomes the holder (stealing it from any other
// process), dispatches queued calls and keeps the lease until the link is
// closed or superseded.
func Dial(ctx context.Context, svc *app.Service, x *hostexec.Executor, id kernel.MachineID) (*Link, error) {
	return DialWith(ctx, svc, x, id, Capabilities())
}

// DialWith is Dial announcing caps: a host that relays model requests
// adds HTTPRelay.
func DialWith(ctx context.Context, svc *app.Service, x *hostexec.Executor, id kernel.MachineID, caps domain.Capabilities) (*Link, error) {
	c := newConn(svc, x, id)
	hello := domain.HelloFrame{
		Machine:      id,
		Version:      domain.ProtocolVersion{Major: proto.Current.Major, Minor: proto.Current.Minor},
		Capabilities: caps,
		Open:         callIDs(x.Open()),
	}
	epoch, err := svc.Connect(ctx, c, domain.TransportInproc, domain.Nonce{}, hello, nil)
	if err != nil {
		c.Close(app.CloseReconnect)
		return nil, err
	}
	c.attach(epoch)
	l := &Link{svc: svc, c: c, id: id, epoch: epoch, held: make(chan error, 1)}
	go func() {
		err := svc.KeepHolding(c.ctx, id, epoch)
		c.Close(app.CloseSuperseded) // the lease is gone or the link closed
		l.held <- err
	}()
	// Calls an earlier process sent that this Executor does not have (the
	// host restarted) end now instead of at their deadlines.
	if err := svc.Reconcile(ctx, id, epoch, callIDs(x.Open())); err != nil {
		l.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	if err := svc.DispatchQueued(ctx, id); err != nil {
		l.Close(context.WithoutCancel(ctx))
		return nil, err
	}
	return l, nil
}

func callIDs(ids []string) []domain.CallID {
	out := make([]domain.CallID, len(ids))
	for i, id := range ids {
		out[i] = domain.CallID(id)
	}
	return out
}

func (l *Link) Machine() kernel.MachineID { return l.id }
func (l *Link) Epoch() domain.Epoch       { return l.epoch }

// Close ends the connection as a daemon going away would: the holder
// enters Grace and calls wait for a reconnect (a new Dial) until it ends.
func (l *Link) Close(ctx context.Context) error {
	l.once.Do(func() {
		l.c.Close(app.CloseReconnect)
		err := l.svc.Disconnect(ctx, l.id, l.epoch)
		if held := <-l.held; held != nil && !errors.Is(held, context.Canceled) && !errors.Is(held, app.ErrLeaseLost) {
			err = errors.Join(err, held)
		}
		l.closeErr = err
	})
	return l.closeErr
}
