package app

import (
	"context"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Frame is one stream frame; exactly one field is set. Trees holds each
// changed tree whole, a tree that is gone as Deleted.
type Frame struct {
	Snapshot    *domain.Snapshot
	Trees       []domain.TreeView
	PrefChanged *domain.PrefChanged
}

// WatchOptions configures a client's initial snapshot on FollowFeed. Zero
// Limit requests an unpaged full snapshot; a positive Limit requests the top
// Limit trees in list order.
type WatchOptions struct {
	Limit int
}

// DefaultCoalesce is how long a feed gathers wakes after the first one
// before it reads.
const DefaultCoalesce = 20 * time.Millisecond

// clientBuffer bounds a client's unsent frames; a client that falls this
// far behind is closed and reconnects to a fresh snapshot.
const clientBuffer = 16

// FollowFeed is the account activity stream. Each owner has one feed: one
// subscription and one reader goroutine tracking seen[tree] -> version across
// the whole owner, independent of each client's head window size. On start,
// the reader subscribes first and seeds seen via Stamps (never a cold full
// snapshot). Each joining client is greeted inside the reader goroutine with
// its own head page (or full snapshot when Limit == 0) ordered strictly before
// subsequent Trees deltas; a burst of wakes is read once, and nothing polls.
type FollowFeed struct {
	subs     FeedSubscriber
	view     ListView
	clock    kernel.Clock
	coalesce time.Duration

	mu     sync.Mutex
	owners map[kernel.OwnerID]*ownerFeed
}

type joinReq struct {
	ch   chan Frame
	opts WatchOptions
}

type ownerFeed struct {
	owner    kernel.OwnerID
	cancel   context.CancelFunc
	clients  map[chan Frame]bool
	waiting  []joinReq
	waitSet  map[chan Frame]bool
	wakeJoin chan struct{}
	// seen is the version of every tree the feed has observed, owned
	// exclusively by the reader goroutine.
	seen map[kernel.TreeID]kernel.Seq
}

func NewFollowFeed(s FeedSubscriber, v ListView, c kernel.Clock, coalesce time.Duration) *FollowFeed {
	return &FollowFeed{subs: s, view: v, clock: c, coalesce: coalesce, owners: map[kernel.OwnerID]*ownerFeed{}}
}

// Watch returns the caller's frames starting with a full snapshot until ctx
// ends, when only this client's channel closes.
func (s *FollowFeed) Watch(ctx context.Context, p kernel.Principal) <-chan Frame {
	return s.WatchWith(ctx, p, WatchOptions{})
}

// WatchWith returns the caller's frames configured by opts until ctx ends,
// when only this client's channel closes. The channel also closes when a feed
// read fails or the client falls behind: the client reconnects.
func (s *FollowFeed) WatchWith(ctx context.Context, p kernel.Principal, opts WatchOptions) <-chan Frame {
	ch := make(chan Frame, clientBuffer)
	if ctx.Err() != nil {
		close(ch)
		return ch
	}
	s.mu.Lock()
	f := s.owners[p.Owner]
	if f == nil {
		fctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &ownerFeed{
			owner:    p.Owner,
			cancel:   cancel,
			clients:  map[chan Frame]bool{},
			waitSet:  map[chan Frame]bool{},
			wakeJoin: make(chan struct{}, 1),
		}
		s.owners[p.Owner] = f
		go s.run(fctx, p.Owner, f)
	}
	f.waiting = append(f.waiting, joinReq{ch: ch, opts: opts})
	f.waitSet[ch] = true
	select {
	case f.wakeJoin <- struct{}{}:
	default:
	}
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		s.drop(p.Owner, f, ch)
		s.mu.Unlock()
	}()
	return ch
}

// drop closes one client; the last one leaving ends the feed. Callers
// hold mu.
func (s *FollowFeed) drop(o kernel.OwnerID, f *ownerFeed, ch chan Frame) {
	if !f.clients[ch] && !f.waitSet[ch] {
		return
	}
	delete(f.clients, ch)
	delete(f.waitSet, ch)
	close(ch)
	if len(f.clients) == 0 && len(f.waitSet) == 0 {
		s.end(o, f)
	}
}

// end closes the feed and every client; a newer feed of the owner stays.
// Callers hold mu.
func (s *FollowFeed) end(o kernel.OwnerID, f *ownerFeed) {
	f.cancel()
	for ch := range f.clients {
		delete(f.clients, ch)
		close(ch)
	}
	for ch := range f.waitSet {
		delete(f.waitSet, ch)
		close(ch)
	}
	f.waiting = nil
	if s.owners[o] == f {
		delete(s.owners, o)
	}
}

func (s *FollowFeed) fail(f *ownerFeed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.end(f.owner, f)
}

func (s *FollowFeed) broadcast(f *ownerFeed, fr Frame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.send(f, fr)
}

// send never blocks: a client whose buffer is full is dropped. Callers
// hold mu.
func (s *FollowFeed) send(f *ownerFeed, fr Frame) {
	for ch := range f.clients {
		s.sendOne(f, ch, fr)
	}
}

// sendOne delivers fr to ch without blocking, dropping ch if full. Callers
// hold mu.
func (s *FollowFeed) sendOne(f *ownerFeed, ch chan Frame, fr Frame) {
	if !f.clients[ch] {
		return
	}
	select {
	case ch <- fr:
	default:
		s.drop(f.owner, f, ch)
	}
}

func prefAll(o kernel.OwnerID) Frame {
	return Frame{PrefChanged: &domain.PrefChanged{Owner: o, Topic: PrefTopicAll}}
}
