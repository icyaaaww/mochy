package app

import (
	"bytes"
	"context"
	"io"
	"iter"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
)

// memStore keeps what Put received. fail, when set, runs first and may block.
type memStore struct {
	RecordingStore
	mu       sync.Mutex
	puts     map[string]int
	captures map[string]domain.Capture
	events   map[string][]domain.Event
	fail     func(ctx context.Context, c domain.Capture) error
}

func newMemStore() *memStore {
	return &memStore{puts: map[string]int{}, captures: map[string]domain.Capture{}, events: map[string][]domain.Event{}}
}

func (s *memStore) Put(ctx context.Context, c domain.Capture, events []domain.Event) error {
	s.mu.Lock()
	s.puts[c.ID]++
	fail := s.fail
	s.mu.Unlock()
	if fail != nil {
		if err := fail(ctx, c); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.captures[c.ID] = c
	s.events[c.ID] = append([]domain.Event(nil), events...)
	return nil
}

// stored is every recording written, its events and its write count.
func (s *memStore) stored() (map[string]domain.Capture, map[string][]domain.Event, map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	captures, events, puts := map[string]domain.Capture{}, map[string][]domain.Event{}, map[string]int{}
	for id, c := range s.captures {
		captures[id], events[id] = c, s.events[id]
	}
	for id, n := range s.puts {
		puts[id] = n
	}
	return captures, events, puts
}

// runRows is the stored recordings of run and their events in time order.
func (s *memStore) runRows(run string) ([]domain.Capture, []domain.Event) {
	captures, events, _ := s.stored()
	var rows []domain.Capture
	var all []domain.Event
	for id, c := range captures {
		if c.RunID == run {
			rows = append(rows, c)
			all = append(all, events[id]...)
		}
	}
	domain.SortEvents(all)
	return rows, all
}

// switches is a ledger repo whose switch a test flips: the ledger opts in
// and out at the times it is set, on the wall clock. err fails every read.
type switches struct {
	mu     sync.Mutex
	ledger map[kernel.OwnerID]*domain.ConsentLedger
	reads  map[kernel.OwnerID]int
	err    error
}

func newSwitches() *switches {
	return &switches{ledger: map[kernel.OwnerID]*domain.ConsentLedger{}, reads: map[kernel.OwnerID]int{}}
}

// set switches owner at the current time.
func (s *switches) set(owner kernel.OwnerID, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.ledger[owner]
	if l == nil {
		nl := domain.NewConsentLedger(owner)
		l = &nl
		s.ledger[owner] = l
	}
	if on {
		l.OptIn(time.Now())
	} else {
		l.OptOut(time.Now())
	}
}

func (s *switches) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func (s *switches) readCount(owner kernel.OwnerID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads[owner]
}

func (s *switches) Get(_ context.Context, owner kernel.OwnerID) (domain.ConsentLedger, Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads[owner]++
	if s.err != nil {
		return domain.ConsentLedger{}, 0, s.err
	}
	if l := s.ledger[owner]; l != nil {
		return domain.RestoreLedger(l.Snapshot()), 1, nil
	}
	return domain.NewConsentLedger(owner), 0, nil
}

func (s *switches) Save(context.Context, domain.ConsentLedger, Version, []domain.ConsentEvent) error {
	panic("capture never saves consent while recording")
}

// alwaysOptedIn is a ledger repo in which every owner opted in long ago.
func alwaysOptedIn() *switches {
	s := newSwitches()
	l := domain.NewConsentLedger("alice")
	l.OptIn(time.Time{})
	s.ledger["alice"] = &l
	return s
}

// hub is a PrefHints whose subscribers a test can count, notify and
// resync.
type hub struct {
	mu         sync.Mutex
	subs       map[chan kernel.OwnerID]bool
	subscribes int
}

func newHub() *hub { return &hub{subs: map[chan kernel.OwnerID]bool{}} }

func (h *hub) Subscribe(ctx context.Context) <-chan kernel.OwnerID {
	ch := make(chan kernel.OwnerID, 16)
	h.mu.Lock()
	h.subs[ch] = true
	h.subscribes++
	h.mu.Unlock()
	context.AfterFunc(ctx, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
		close(ch)
	})
	return ch
}

// publish delivers o to every subscriber; "" is a resync.
func (h *hub) publish(o kernel.OwnerID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		ch <- o
	}
}

func (h *hub) subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// runCache starts c on a context the test's cleanup ends; stop ends it at
// once and waits.
func runCache(t *testing.T, c *ConsentCache) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// upstream is an egress.Sender answering each request with respond.
type upstream func(r egress.Request) (*http.Response, error)

func (upstream) Ready(context.Context, egress.Target) egress.Readiness { return egress.Readiness{} }

func (u upstream) Send(ctx context.Context, _ egress.Target, r egress.Request) (*egress.Response, error) {
	resp, err := u(r)
	if err != nil {
		return nil, &egress.Error{Kind: egress.KindUnreachable, MaybeSent: true, Err: err}
	}
	var body iter.Seq2[[]byte, error]
	if resp.Body != nil {
		body = chunks(ctx, resp.Body)
	}
	return &egress.Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// chunks reads r as the response body, as the direct sender does.
func chunks(ctx context.Context, r io.ReadCloser) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		defer r.Close()
		buf := make([]byte, 512)
		for {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			n, err := r.Read(buf)
			if n > 0 && !yield(bytes.Clone(buf[:n]), nil) {
				return
			}
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(nil, err)
				return
			}
		}
	}
}

// respond answers every request with body.
func respond(body func() io.ReadCloser) upstream {
	return func(egress.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body()}, nil
	}
}

// lineage is the attempt the test calls are made in.
var lineage = egress.Attempt{Tree: "tree", Branch: "branch", Run: "run", CatalogModelID: "m", Format: "openai"}

// post sends one model call of alice in lineage through r over up, as a
// model client does: one egress binding per round trip.
func post(t *testing.T, ctx context.Context, r *Recorder, up egress.Sender) (*http.Response, error) {
	t.Helper()
	return postAs(t, ctx, r, up, "alice", lineage, `{"q":1}`)
}

func postAs(t *testing.T, ctx context.Context, r *Recorder, up egress.Sender, owner kernel.OwnerID, a egress.Attempt, body string) (*http.Response, error) {
	t.Helper()
	rt := egress.RoundTripper(Sender{Next: up, Rec: r}, egress.Target{Location: egress.LocationServer, Owner: owner},
		egress.RequestTemplate{ID: "req", Attempt: a}, nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://model.invalid/chat", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	return (&http.Client{Transport: rt}).Do(req)
}

// call makes one model call that reads its whole answer.
func callModel(t *testing.T, ctx context.Context, r *Recorder, up egress.Sender, owner kernel.OwnerID, a egress.Attempt, body string) {
	t.Helper()
	resp, err := postAs(t, ctx, r, up, owner, a, body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

var clock = wallclock.Clock{}
