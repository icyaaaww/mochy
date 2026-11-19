package worktest

import (
	"context"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

// The degraded index does the worst the Candidates contract allows to the
// Due half: it drops due items, repeats them, returns stale ones, reports
// NextDue late or not at all, and now and then loses everything it knew.
// Takeovers stay exact. Every inexact answer is made up within makeUpWithin
// by a ready Hint, a lost index by a Resync.
const (
	dropRate     = 0.3
	repeatRate   = 0.2
	staleRate    = 0.3
	lateRate     = 0.2
	missRate     = 0.1
	loseRate     = 0.05
	maxLate      = time.Hour
	makeUpWithin = 20 * time.Millisecond
)

// Degraded is an exact app.Items with its Due half answered by the
// degraded index, and the app.Hints a ClaimLoop on it subscribes to: the
// inner Hints plus the index's make-up wakes.
type Degraded struct {
	app.Items
	hints app.Hints

	mu     sync.Mutex
	rnd    *rand.Rand
	seen   map[domain.ItemID]domain.ClaimableView // what the index once listed
	subs   map[chan store.Hint][]string
	closed bool
}

// Degrade wraps inner and the hints its commits publish. Its random
// choices come from one logged seed; its pending wakes stop when t ends.
func Degrade(t testing.TB, inner app.Items, hints app.Hints) *Degraded {
	seed := rand.Uint64()
	t.Logf("degraded candidates seed %d", seed)
	d := &Degraded{
		Items: inner, hints: hints, rnd: rand.New(rand.NewPCG(seed, seed>>1|1)),
		seen: map[domain.ItemID]domain.ClaimableView{}, subs: map[chan store.Hint][]string{},
	}
	t.Cleanup(func() { d.mu.Lock(); d.closed = true; d.mu.Unlock() })
	return d
}

func (d *Degraded) Candidates(ctx context.Context, kinds []domain.KindName, now time.Time, limit int) (app.Round, error) {
	exact, err := d.Items.Candidates(ctx, kinds, now, limit)
	if err != nil {
		return app.Round{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	r := app.Round{Takeovers: exact.Takeovers}
	if d.rnd.Float64() < loseRate {
		clear(d.seen)
		d.later(true)
		return r, nil
	}
	room := limit - len(r.Takeovers)
	owed := false
	for _, v := range exact.Due {
		d.seen[v.ID] = v
		if d.rnd.Float64() < dropRate {
			owed = true
			continue
		}
		r.Due = append(r.Due, v)
	}
	// Stale and repeated views only fill room the real ones left, so a
	// short answer is always a drop, and a drop is always made up.
	for _, v := range d.seen {
		if len(r.Due) < room && slices.Contains(kinds, v.Kind) && !has(r.Due, v.ID) && d.rnd.Float64() < staleRate {
			r.Due = append(r.Due, v)
		}
	}
	for i := 0; i < len(r.Due) && len(r.Due) < room; i++ {
		if d.rnd.Float64() < repeatRate {
			r.Due = append(r.Due, r.Due[i])
		}
	}
	d.rnd.Shuffle(len(r.Due), func(i, j int) { r.Due[i], r.Due[j] = r.Due[j], r.Due[i] })
	switch x := d.rnd.Float64(); {
	case !exact.HasNext:
	case x < missRate:
		owed = true
	case x < missRate+lateRate:
		r.NextDue, r.HasNext = exact.NextDue.Add(time.Duration(1+d.rnd.Int64N(int64(maxLate)))), true
		owed = true
	default:
		r.NextDue, r.HasNext = exact.NextDue, true
	}
	if owed {
		d.later(false)
	}
	return r, nil
}

// later makes up for an inexact answer within makeUpWithin: a ready Hint,
// or a Resync for a lost index. Called with d.mu held.
func (d *Degraded) later(resync bool) {
	delay := time.Duration(d.rnd.Int64N(int64(makeUpWithin)))
	time.AfterFunc(delay, func() { d.wake(resync) })
}

func (d *Degraded) wake(resync bool) {
	h := store.Hint{Topic: app.TopicReady, Payload: app.EncodeReady(time.Now())}
	if resync {
		h = store.Hint{Topic: store.ResyncTopic}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	for ch, topics := range d.subs {
		if !resync && !slices.Contains(topics, h.Topic) {
			continue
		}
		select {
		case ch <- h:
		default: // a full queue already holds a wake to the same re-read
		}
	}
}

// Subscribe is the inner subscription with the index's wakes merged in.
func (d *Degraded) Subscribe(ctx context.Context, topics ...string) <-chan store.Hint {
	return d.merge(ctx, d.hints.Subscribe(ctx, topics...), topics)
}

// own is the index's make-up wakes alone, so a case sees whether the
// index makes up for its own answers, not a commit's earlier Hint.
func (d *Degraded) own(ctx context.Context) <-chan store.Hint {
	return d.merge(ctx, nil, []string{app.TopicReady})
}

// merge forwards inner (nil for none) and the index's wakes to topics.
func (d *Degraded) merge(ctx context.Context, inner <-chan store.Hint, topics []string) <-chan store.Hint {
	inj := make(chan store.Hint, 16)
	d.mu.Lock()
	d.subs[inj] = topics
	d.mu.Unlock()
	out := make(chan store.Hint)
	go func() {
		defer close(out)
		defer func() { d.mu.Lock(); delete(d.subs, inj); d.mu.Unlock() }()
		for {
			var h store.Hint
			select {
			case <-ctx.Done():
				return
			case x, ok := <-inner:
				if !ok {
					return
				}
				h = x
			case h = <-inj:
			}
			select {
			case out <- h:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// DegradeSubject is s with its Items degraded; its Wakes are the degraded
// index's own.
func DegradeSubject(t testing.TB, s Subject, hints app.Hints) Subject {
	return degradedSubject{Subject: s, d: Degrade(t, s.Items(), hints)}
}

type degradedSubject struct {
	Subject
	d *Degraded
}

func (s degradedSubject) Items() app.Items { return s.d }

func (s degradedSubject) Wakes(ctx context.Context) <-chan store.Hint {
	return s.d.own(ctx)
}
