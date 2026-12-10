//go:build darwin || linux || windows

package execenv_test

import (
	"context"
	"fmt"
	"iter"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	machineenv "github.com/mochyai/mochy/internal/machine/execenv"
)

// unsent is the machine context: its first call is one the connection did
// not take, then it answers every op with an ensured world.
type unsent struct {
	calls int
}

func (m *unsent) GetStatus(context.Context, kernel.OwnerID, kernel.MachineID) (domain.StatusView, error) {
	return domain.StatusView{Presence: domain.PresenceOnline}, nil
}

func (m *unsent) Defer(context.Context, kernel.OwnerID, kernel.MachineID, domain.CallID, domain.Op) error {
	return nil
}

func (m *unsent) Invoke(context.Context, app.InvokeRequest) iter.Seq2[domain.BodyChunk, error] {
	m.calls++
	if m.calls == 1 {
		return func(yield func(domain.BodyChunk, error) bool) {
			yield(domain.BodyChunk{}, fmt.Errorf("%w: %w", execenv.ErrUnavailable, app.ErrConnClosed))
		}
	}
	done := domain.Completed()
	return func(yield func(domain.BodyChunk, error) bool) {
		if !yield(domain.BodyChunk{Data: []byte(`{"result":{"inc":"i1"}}`)}, nil) {
			return
		}
		yield(domain.BodyChunk{Seq: 1, End: &done}, nil)
	}
}

// A call the connection did not take is sent again, as a call of its own,
// so an op that never reached the machine is not the tool's failure.
func TestAnUnsentCallIsSentAgain(t *testing.T) {
	m := &unsent{}
	p := machineenv.New(m, wallClock{}, time.Minute, 32<<20)
	ref, err := p.Ensure(context.Background(), machineenv.WorldKey(kernel.MachineID("m1"), "mount"), execenv.Spec{Owner: "o1"})
	if err != nil || ref.Handle == "" {
		t.Fatalf("Ensure = %+v, %v", ref, err)
	}
	if m.calls != 2 {
		t.Fatalf("the machine saw %d calls, want the unsent one and the retry", m.calls)
	}
}

// wallClock is a real clock for the provider.
type wallClock struct{}

func (wallClock) Now() time.Time                        { return time.Now() }
func (wallClock) NewTimer(d time.Duration) kernel.Timer { return wallTimer{time.NewTimer(d)} }

type wallTimer struct{ t *time.Timer }

func (t wallTimer) C() <-chan time.Time { return t.t.C }
func (t wallTimer) Stop() bool          { return t.t.Stop() }
