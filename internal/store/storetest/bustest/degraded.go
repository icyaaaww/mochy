package bustest

import (
	"context"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
)

// The degraded bus does the worst the contract allows: it drops, merges,
// repeats and delays Hints on both sides, never delivers at once (not even
// in-process), and does not dedupe; every drop is made up by a Resync
// within resyncWithin. A Resync itself is only delayed or repeated.
const (
	dropRate     = 0.2
	repeatRate   = 0.2
	maxDelay     = 20 * time.Millisecond
	resyncWithin = 100 * time.Millisecond
)

// Degraded is the per-instance constructor of the degraded bus over each
// instance's own bus, for a store opened with pg.OpenWith or
// sqlite.OpenWith. Its random choices are seeded from one logged seed.
func Degraded(t testing.TB) hintbus.New {
	next := seeds(t)
	return func(ctx context.Context, in hintbus.Instance) (hintbus.Bus, error) {
		inner, err := in.Builtin(ctx)
		if err != nil {
			return nil, err
		}
		return degrade(inner, next()), nil
	}
}

// Degrade is env with every bus it opens degraded.
func Degrade(t testing.TB, env Env) Env {
	next, open := seeds(t), env.Open
	env.Open = func(t *testing.T, instance string, slow bool) hintbus.Bus {
		b := degrade(open(t, instance, slow), next())
		t.Cleanup(func() { _ = b.Close() })
		return b
	}
	return env
}

// seeds returns one seed per bus, all derived from one logged seed.
func seeds(t testing.TB) func() uint64 {
	seed := rand.Uint64()
	t.Logf("degraded bus seed %d", seed)
	var n atomic.Uint64
	return func() uint64 { return seed + n.Add(1) }
}

type degraded struct {
	inner hintbus.Bus

	mu      sync.Mutex
	rnd     *rand.Rand
	pending map[*time.Timer][]store.Hint // delayed sends to inner
	closed  bool
	once    sync.Once
}

func degrade(inner hintbus.Bus, seed uint64) *degraded {
	return &degraded{inner: inner, rnd: rand.New(rand.NewPCG(seed, seed>>1|1)), pending: map[*time.Timer][]store.Hint{}}
}

// fate draws what happens to one Hint: dropped (never a Resync), how many
// times it is sent, and after what delay.
func (d *degraded) fate(resync bool) (drop bool, times int, delay time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !resync && d.rnd.Float64() < dropRate {
		return true, 0, time.Duration(d.rnd.Int64N(int64(resyncWithin)))
	}
	times = 1
	if d.rnd.Float64() < repeatRate {
		times = 2
	}
	return false, times, 1 + time.Duration(d.rnd.Int64N(int64(maxDelay)))
}

// Publish sends each Hint on to the other processes late, perhaps twice;
// a dropped one is replaced by a Resync to every process of the instance.
func (d *degraded) Publish(hs []store.Hint) {
	for _, h := range hs {
		drop, times, delay := d.fate(h.IsResync())
		if drop {
			h, times = store.Hint{Topic: store.ResyncTopic}, 1
		}
		for range times {
			d.later(delay, h)
		}
	}
}

// later sends h to inner after delay; Close sends it at once.
func (d *degraded) later(delay time.Duration, h store.Hint) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		d.inner.Publish([]store.Hint{h})
		return
	}
	var tm *time.Timer
	tm = time.AfterFunc(delay, func() {
		d.mu.Lock()
		hs, ok := d.pending[tm]
		delete(d.pending, tm)
		d.mu.Unlock()
		if ok {
			d.inner.Publish(hs)
		}
	})
	d.pending[tm] = []store.Hint{h}
}

func (d *degraded) Resync() { d.inner.Resync() }

// Close sends every delayed Hint, then closes the inner bus, which sends
// what it still queued. An entry leaves pending only under d.mu, so one
// whose timer fired but has not taken d.mu yet is sent here, and its
// callback then finds nothing.
func (d *degraded) Close() error {
	var err error
	d.once.Do(func() {
		d.mu.Lock()
		d.closed = true
		var hs []store.Hint
		for tm, p := range d.pending {
			tm.Stop()
			hs = append(hs, p...)
			delete(d.pending, tm)
		}
		d.mu.Unlock()
		if len(hs) > 0 {
			d.inner.Publish(hs)
		}
		err = d.inner.Close()
	})
	return err
}

// Subscribe relays the inner subscription late: each Hint is dropped (and
// a Resync follows within resyncWithin), merged with an equal one still
// waiting, or delivered after a delay, perhaps twice.
func (d *degraded) Subscribe(ctx context.Context, topics ...string) <-chan store.Hint {
	in := d.inner.Subscribe(ctx, topics...)
	out := make(chan store.Hint, 256)
	go d.relay(in, out)
	return out
}

func (d *degraded) relay(in <-chan store.Hint, out chan store.Hint) {
	type key [2]string
	due := make(chan store.Hint)
	done := make(chan struct{})
	defer close(out)
	defer close(done)
	waiting := map[key]bool{}
	later := func(after time.Duration, h store.Hint) {
		time.AfterFunc(after, func() {
			select {
			case due <- h:
			case <-done:
			}
		})
	}
	for {
		select {
		case h, ok := <-in:
			if !ok {
				return
			}
			drop, times, delay := d.fate(h.IsResync())
			if drop {
				h = store.Hint{Topic: store.ResyncTopic}
			}
			if k := (key{h.Topic, string(h.Payload)}); !waiting[k] {
				waiting[k] = true // an equal Hint arriving meanwhile merges into this one
				later(delay, h)
			}
			if times > 1 {
				later(delay+time.Millisecond, h)
			}
		case h := <-due:
			delete(waiting, key{h.Topic, string(h.Payload)})
			hintbus.Deliver(out, h)
		}
	}
}
