// Package redisbus is the HintBus over Redis pub/sub, the wake-up
// transport a multi-instance PG deployment may pick instead of the
// engine's own NOTIFY (host/domain's forms table). Redis keeps nothing: it
// hands a message at most once to the subscribers connected when it is
// published and loses it for every other. The bus meets the hintbus
// contract anyway, because the contract asks only that a lost Hint become
// a Resync; correctness stays on the store.
//
// Each instance has one channel. A Hint reaches every process, its own
// included, only through Redis. The subscription is the bus's only state,
// so every resubscription after the first is followed by a Resync.
package redisbus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
)

const (
	// subBuffer bounds a subscriber's backlog (hintbus.Deliver).
	subBuffer = 256
	// maxPending bounds the Hints waiting for the next send; beyond it the
	// queue sends one Resync in place of the Hints it drops.
	maxPending = 4096
	minBackoff = 50 * time.Millisecond
	maxBackoff = 2 * time.Second
	// closeFlush bounds Close's last send of what is still queued.
	closeFlush = time.Second
)

// New is the per-instance constructor over the Redis rawURL names
// (redis:// or rediss://, go-redis's URL form). The channel is named after
// the instance's ID, so instances never share one; deployments that name
// their PG database alike need a Redis, or a Redis database number, each.
// A URL that does not parse is an error here; a Redis that cannot be
// reached fails the store's Open.
func New(rawURL string) (hintbus.New, error) {
	opt, err := redis.ParseURL(rawURL)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // url.Error quotes the URL, password included
		}
		return nil, fmt.Errorf("redisbus: hint bus URL: %w", err)
	}
	return newWith(opt), nil
}

// newWith is New over parsed options.
func newWith(opt *redis.Options) hintbus.New {
	return func(ctx context.Context, in hintbus.Instance) (hintbus.Bus, error) {
		return start(ctx, opt, channel(in.ID), 0)
	}
}

func channel(id string) string { return "mochy:hints:" + id }

type bus struct {
	client  *redis.Client
	ps      *redis.PubSub
	channel string
	flush   time.Duration

	smu    sync.Mutex
	subs   map[*sub]struct{}
	closed bool

	mu      sync.Mutex
	pending map[[2]string]bool
	order   []store.Hint
	kick    chan struct{}

	cancel context.CancelFunc
	wg     sync.WaitGroup
	once   sync.Once
	err    error
}

type sub struct {
	topics []string
	ch     chan store.Hint
}

// wire is one Hint in a message; a message is a JSON array of them.
type wire struct {
	Topic   string `json:"t"`
	Payload []byte `json:"p,omitempty"`
}

// start returns once Redis confirmed the subscription, so every Hint sent
// after Open reaches this bus. flush is the least time between two sends.
func start(ctx context.Context, opt *redis.Options, channel string, flush time.Duration) (*bus, error) {
	o := *opt // NewClient fills in defaults on the options it is given
	client := redis.NewClient(&o)
	ps := client.Subscribe(ctx, channel)
	if err := confirmed(ctx, ps); err != nil {
		return nil, errors.Join(err, ps.Close(), client.Close())
	}
	runCtx, cancel := context.WithCancel(context.Background())
	b := &bus{
		client: client, ps: ps, channel: channel, flush: flush, subs: map[*sub]struct{}{},
		pending: map[[2]string]bool{}, kick: make(chan struct{}, 1), cancel: cancel,
	}
	b.wg.Add(2)
	go b.sendLoop(runCtx)
	go b.receiveLoop(runCtx)
	return b, nil
}

// confirmed waits for the first subscription confirmation.
func confirmed(ctx context.Context, ps *redis.PubSub) error {
	msg, err := ps.Receive(ctx)
	if err != nil {
		return fmt.Errorf("redisbus: subscribe: %w", err)
	}
	if s, ok := msg.(*redis.Subscription); !ok || s.Kind != "subscribe" {
		return fmt.Errorf("redisbus: subscribe: unexpected first reply %v", msg)
	}
	return nil
}

// Publish queues hs for Redis; this process's subscribers get them back
// from Redis like every other's.
func (b *bus) Publish(hs []store.Hint) {
	b.mu.Lock()
	for _, h := range hs {
		if len(b.order) >= maxPending {
			h = store.Hint{Topic: store.ResyncTopic}
		}
		k := [2]string{h.Topic, string(h.Payload)}
		if b.pending[k] {
			continue
		}
		b.pending[k] = true
		b.order = append(b.order, h)
	}
	b.mu.Unlock()
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// Resync tells this process's subscribers only.
func (b *bus) Resync() { b.deliver(store.Hint{Topic: store.ResyncTopic}) }

func (b *bus) Subscribe(ctx context.Context, topics ...string) <-chan store.Hint {
	s := &sub{topics: slices.Clone(topics), ch: make(chan store.Hint, subBuffer)}
	b.smu.Lock()
	defer b.smu.Unlock()
	if b.closed {
		close(s.ch)
		return s.ch
	}
	b.subs[s] = struct{}{}
	context.AfterFunc(ctx, func() { b.drop(s) })
	return s.ch
}

// deliver never blocks. A Resync goes to every subscriber.
func (b *bus) deliver(hs ...store.Hint) {
	b.smu.Lock()
	defer b.smu.Unlock()
	for s := range b.subs {
		for _, h := range hs {
			if !h.IsResync() && len(s.topics) > 0 && !slices.Contains(s.topics, h.Topic) {
				continue
			}
			hintbus.Deliver(s.ch, h)
		}
	}
}

func (b *bus) drop(s *sub) {
	b.smu.Lock()
	defer b.smu.Unlock()
	if _, ok := b.subs[s]; ok {
		delete(b.subs, s)
		close(s.ch)
	}
}

// Close stops the loops, sends what is still queued once on its own
// bounded ctx, then closes every subscription and the client.
func (b *bus) Close() error {
	b.once.Do(func() {
		b.cancel()
		psErr := b.ps.Close() // ends a Receive blocked on the connection
		b.wg.Wait()
		var sendErr error
		if hs := b.take(); len(hs) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), closeFlush)
			sendErr = b.send(ctx, hs)
			cancel()
		}
		b.smu.Lock()
		b.closed = true
		for s := range b.subs {
			delete(b.subs, s)
			close(s.ch)
		}
		b.smu.Unlock()
		b.err = errors.Join(psErr, sendErr, b.client.Close())
	})
	return b.err
}

func (b *bus) take() []store.Hint {
	b.mu.Lock()
	defer b.mu.Unlock()
	hs := b.order
	b.order, b.pending = nil, map[[2]string]bool{}
	return hs
}

// sendLoop sends at most once per flush; Hints published in between
// coalesce into the next send. A failed send queues its Hints again and
// backs off: no reader polls, so a live sender must not lose them.
func (b *bus) sendLoop(ctx context.Context) {
	defer b.wg.Done()
	wait := b.flush
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.kick:
		}
		if hs := b.take(); len(hs) > 0 {
			if err := b.send(ctx, hs); err != nil {
				if ctx.Err() == nil {
					slog.Warn("redisbus: hint send failed; retrying", "err", err)
				}
				b.Publish(hs)
				wait = min(max(2*wait, minBackoff), maxBackoff)
			} else {
				wait = b.flush
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// send publishes hs as one message. Redis delivers it to the subscribers
// connected now, at most once each.
func (b *bus) send(ctx context.Context, hs []store.Hint) error {
	ws := make([]wire, len(hs))
	for i, h := range hs {
		ws[i] = wire{Topic: h.Topic, Payload: h.Payload}
	}
	m, _ := json.Marshal(ws) // plain fields always marshal
	return b.client.Publish(ctx, b.channel, m).Err()
}

// receiveLoop relays the channel to this process's subscribers. After a
// failed Receive the next one reconnects and resubscribes; Redis kept
// nothing sent in between, so the confirmation of every resubscription is
// followed by a Resync. An error reply (a resubscription refused, as by a
// Redis still loading) keeps the connection but subscribes it to nothing,
// so the channel is subscribed again on it.
func (b *bus) receiveLoop(ctx context.Context) {
	defer b.wg.Done()
	backoff := minBackoff
	for ctx.Err() == nil {
		msg, err := b.ps.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("redisbus: subscription lost; resubscribing", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, maxBackoff)
			if rerr := redis.Error(nil); errors.As(err, &rerr) {
				_ = b.ps.Subscribe(ctx, b.channel) // a failed write reconnects on the next Receive
			}
			continue
		}
		backoff = minBackoff
		switch m := msg.(type) {
		case *redis.Subscription:
			if m.Kind == "subscribe" {
				b.deliver(store.Hint{Topic: store.ResyncTopic})
			}
		case *redis.Message:
			b.relay(m.Payload)
		}
	}
}

// relay delivers one message's Hints. A message that does not decode is
// lost like any other, and a Resync takes its place.
func (b *bus) relay(payload string) {
	var ws []wire
	if err := json.Unmarshal([]byte(payload), &ws); err != nil {
		slog.Warn("redisbus: undecodable message; resyncing", "err", err)
		b.deliver(store.Hint{Topic: store.ResyncTopic})
		return
	}
	hs := make([]store.Hint, len(ws))
	for i, w := range ws {
		hs[i] = store.Hint{Topic: w.Topic, Payload: w.Payload}
	}
	b.deliver(hs...)
}
