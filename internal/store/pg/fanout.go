package pg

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

// fanout delivers Hints to this process's subscribers of one instance.
type fanout struct {
	mu     sync.Mutex
	subs   map[*sub]struct{}
	closed bool
}

type sub struct {
	topics []string
	ch     chan store.Hint
}

func newFanout() *fanout { return &fanout{subs: map[*sub]struct{}{}} }

// deliver never blocks. A Resync goes to every subscriber.
func (f *fanout) deliver(hs ...store.Hint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for s := range f.subs {
		for _, h := range hs {
			if !h.IsResync() && len(s.topics) > 0 && !slices.Contains(s.topics, h.Topic) {
				continue
			}
			hintbus.Deliver(s.ch, h)
		}
	}
}

func (f *fanout) subscribe(ctx context.Context, topics []string) <-chan store.Hint {
	s := &sub{topics: slices.Clone(topics), ch: make(chan store.Hint, subBuffer)}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		close(s.ch)
		return s.ch
	}
	f.subs[s] = struct{}{}
	context.AfterFunc(ctx, func() { f.drop(s) })
	return s.ch
}

func (f *fanout) drop(s *sub) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.subs[s]; ok {
		delete(f.subs, s)
		close(s.ch)
	}
}

func (f *fanout) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for s := range f.subs {
		delete(f.subs, s)
		close(s.ch)
	}
}
