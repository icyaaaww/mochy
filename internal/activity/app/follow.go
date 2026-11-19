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

// DefaultCoalesce is how long a feed gathers wakes after the first one
// before it reads (old activity_feed 20ms).
const DefaultCoalesce = 20 * time.Millisecond

// clientBuffer bounds a client's unsent frames; a client that falls this
// far behind is closed and reconnects to a fresh snapshot.
const clientBuffer = 16

// FollowFeed is the account activity stream. Each owner has one feed: one
// subscription and one reader shared by all its clients, holding the
// latest snapshot. A client gets that snapshot first, then each changed
// tree whole. A wake names its trees and the feed re-reads only those; a
// Resync compares every tree's version with the ones the feed has seen.
// There is no cursor across trees: a version taken before an earlier one
// commits cannot be skipped, since each tree's version rises under its row
// lock and a wake follows its commit (D-r1-4). A burst of wakes is read
// once, and nothing polls (D-act-23).
type FollowFeed struct {
	subs     FeedSubscriber
	view     ListView
	clock    kernel.Clock
	coalesce time.Duration

	mu     sync.Mutex
	owners map[kernel.OwnerID]*ownerFeed
}

type ownerFeed struct {
	owner   kernel.OwnerID
	cancel  context.CancelFunc
	clients map[chan Frame]bool
	latest  *domain.Snapshot
	// seen is the version of every tree the feed has read, listed or not.
	seen map[kernel.TreeID]kernel.Seq
}

func NewFollowFeed(s FeedSubscriber, v ListView, c kernel.Clock, coalesce time.Duration) *FollowFeed {
	return &FollowFeed{subs: s, view: v, clock: c, coalesce: coalesce, owners: map[kernel.OwnerID]*ownerFeed{}}
}

// Watch returns the caller's frames until ctx ends, when the channel
// closes; only this client's channel closes. The channel also closes when
// the feed's read fails or the client falls behind: the client reconnects.
func (s *FollowFeed) Watch(ctx context.Context, p kernel.Principal) <-chan Frame {
	ch := make(chan Frame, clientBuffer)
	s.mu.Lock()
	f := s.owners[p.Owner]
	if f == nil {
		fctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &ownerFeed{owner: p.Owner, cancel: cancel, clients: map[chan Frame]bool{}}
		s.owners[p.Owner] = f
		go s.run(fctx, p.Owner, f)
	}
	f.clients[ch] = true
	if f.latest != nil {
		s.greet(f, ch)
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

// greet sends a client its first frames: the cached snapshot, then
// pref-changed "*", since a preference change has no cursor and may have
// passed before the client joined (D-act-26).
func (s *FollowFeed) greet(f *ownerFeed, ch chan Frame) {
	ch <- Frame{Snapshot: f.latest}
	ch <- prefAll(f.owner)
}

// drop closes one client; the last one leaving ends the feed. Callers
// hold mu.
func (s *FollowFeed) drop(o kernel.OwnerID, f *ownerFeed, ch chan Frame) {
	if !f.clients[ch] {
		return
	}
	delete(f.clients, ch)
	close(ch)
	if len(f.clients) == 0 {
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
		select {
		case ch <- fr:
		default:
			s.drop(f.owner, f, ch)
		}
	}
}

func prefAll(o kernel.OwnerID) Frame {
	return Frame{PrefChanged: &domain.PrefChanged{Owner: o, Topic: PrefTopicAll}}
}
