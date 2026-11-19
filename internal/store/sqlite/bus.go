package sqlite

import (
	"context"
	"slices"
	"sync"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
)

// subBuffer bounds a subscriber's backlog; a subscriber that falls this
// far behind misses Hints and gets a Resync in their place (hintbus.Deliver).
const subBuffer = 256

// bus is the in-process HintBus of one instance. SQLite serves one process,
// so delivery after commit is a direct fan-out and never reconnects.
type bus struct {
	mu     sync.Mutex
	subs   map[*sub]struct{}
	closed bool
}

type sub struct {
	topics []string
	ch     chan store.Hint
}

func newBus() *bus { return &bus{subs: map[*sub]struct{}{}} }

func (b *bus) Publish(hs []store.Hint) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs {
		for _, h := range hs {
			if !h.IsResync() && len(s.topics) > 0 && !slices.Contains(s.topics, h.Topic) {
				continue
			}
			hintbus.Deliver(s.ch, h)
		}
	}
}

// Resync goes to every subscriber; the bus is this process's own.
func (b *bus) Resync() { b.Publish([]store.Hint{{Topic: store.ResyncTopic}}) }

func (b *bus) Subscribe(ctx context.Context, topics ...string) <-chan store.Hint {
	s := &sub{topics: slices.Clone(topics), ch: make(chan store.Hint, subBuffer)}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(s.ch)
		return s.ch
	}
	b.subs[s] = struct{}{}
	context.AfterFunc(ctx, func() { b.drop(s) })
	return s.ch
}

func (b *bus) drop(s *sub) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[s]; ok {
		delete(b.subs, s)
		close(s.ch)
	}
}

func (b *bus) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for s := range b.subs {
		delete(b.subs, s)
		close(s.ch)
	}
	return nil
}
