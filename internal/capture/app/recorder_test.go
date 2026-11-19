package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/egress"
)

func testLimits() recorderLimits {
	return recorderLimits{budget: 1 << 20, retryMin: time.Millisecond, retryMax: 5 * time.Millisecond, retryFor: time.Minute, closeWait: 5 * time.Second}
}

// newTestRecorder judges against a ledger in which alice opted in long ago;
// cache, when set, is the switch the cache reads (on by default).
func newTestRecorder(t *testing.T, store RecordingStore, cache ConsentRepo, limits recorderLimits) *Recorder {
	t.Helper()
	if cache == nil {
		cache = alwaysOptedIn()
	}
	c := newConsentCache(cache, newHub(), clock, consentIdleTTL, consentSweep)
	runCache(t, c)
	r := newRecorder(store, alwaysOptedIn(), c, clock, limits)
	t.Cleanup(func() { r.Close() })
	return r
}

func oneCapture(t *testing.T, store *memStore) (domain.Capture, []domain.Event) {
	t.Helper()
	captures, events, puts := store.stored()
	if len(captures) != 1 {
		t.Fatalf("%d captures, want 1", len(captures))
	}
	for id, c := range captures {
		if puts[id] != 1 {
			t.Fatalf("capture written %d times", puts[id])
		}
		return c, events[id]
	}
	panic("unreachable")
}

func kindCount(events []domain.Event) map[string]int {
	out := map[string]int{}
	for _, e := range events {
		out[e.Kind]++
	}
	return out
}

// A call seals once, at whichever of its ends comes first; ending it again
// (Close after EOF, the context ending afterwards) writes nothing more.
func TestCallSealsOnceAtEachEnd(t *testing.T) {
	for name, tc := range map[string]struct {
		run      func(t *testing.T, ctx context.Context, cancel context.CancelFunc, r *Recorder, store *memStore)
		last     string
		hasError bool
	}{
		"eof": {
			run: func(t *testing.T, ctx context.Context, _ context.CancelFunc, r *Recorder, _ *memStore) {
				resp, err := post(t, ctx, r, respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader("data: x\n\n")) }))
				if err != nil {
					t.Fatal(err)
				}
				io.ReadAll(resp.Body)
				resp.Body.Close()
			},
			last: domain.KindLLMResponseBodyEnd,
		},
		"close before eof": {
			run: func(t *testing.T, ctx context.Context, _ context.CancelFunc, r *Recorder, _ *memStore) {
				resp, err := post(t, ctx, r, respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader("data: x\n\ndata: y\n\n")) }))
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Read(make([]byte, 4))
				resp.Body.Close()
			},
			last: domain.KindLLMResponseBodyEnd,
		},
		"connection failure": {
			run: func(t *testing.T, ctx context.Context, _ context.CancelFunc, r *Recorder, _ *memStore) {
				refused := upstream(func(egress.Request) (*http.Response, error) { return nil, errors.New("connection refused") })
				if _, err := post(t, ctx, r, refused); err == nil {
					t.Fatal("expected connection failure")
				}
			},
			last: domain.KindLLMError, hasError: true,
		},
		"context canceled while streaming": {
			run: func(t *testing.T, ctx context.Context, cancel context.CancelFunc, r *Recorder, store *memStore) {
				resp, err := post(t, ctx, r, respond(func() io.ReadCloser { pr, _ := io.Pipe(); return pr }))
				if err != nil {
					t.Fatal(err)
				}
				cancel() // the pipe never ends: only the context seals
				eventually(t, "the canceled call is sealed", func() bool { c, _, _ := store.stored(); return len(c) == 1 })
				resp.Body.Close()
			},
			last: domain.KindLLMError,
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			r := newTestRecorder(t, store, nil, testLimits())
			ctx, cancel := context.WithCancel(t.Context())
			tc.run(t, ctx, cancel, r, store)
			cancel()
			r.Close() // waits for the write
			c, events := oneCapture(t, store)
			kinds := kindCount(events)
			if ends := kinds[domain.KindLLMError] + kinds[domain.KindLLMResponseBodyEnd]; ends != 1 || events[len(events)-1].Kind != tc.last {
				t.Fatalf("ends %v, last %s, want one %s", kinds, events[len(events)-1].Kind, tc.last)
			}
			if events[0].Kind != domain.KindProviderConfig || kinds[domain.KindLLMRequest] != 1 {
				t.Fatalf("call does not open with provider_config, llm_request: %v", kinds)
			}
			if c.HasError != tc.hasError || c.Model != "m" || c.RunID != "run" || c.ThreadID != "tree" || c.Source != "server" {
				t.Fatalf("capture %+v", c)
			}
			if r.used.Load() != 0 {
				t.Fatalf("budget not released: %d", r.used.Load())
			}
		})
	}
}

type endlessReader []byte

func (e endlessReader) Read(p []byte) (int, error) { return copy(p, e), nil }

// Reads after the call sealed reach the caller but append nothing (run
// with -race: the writer reads the events while the caller keeps reading).
func TestReadAfterSealAppendsNothing(t *testing.T) {
	store := newMemStore()
	r := newTestRecorder(t, store, nil, testLimits())
	chunk := bytes.Repeat([]byte("x"), 512)
	endless := upstream(func(egress.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(endlessReader(chunk))}, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The upstream reads on after the caller's ctx ends; only the recording
	// stops.
	resp, err := postAs(t, ctx, r, upstreamIgnoringCancel{endless}, "alice", lineage, `{"q":1}`)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(chunk))
	read := 0
	readSome := func(n int) error {
		for range n {
			k, err := resp.Body.Read(buf)
			if err != nil {
				return err
			}
			read += k
		}
		return nil
	}
	if err := readSome(4); err != nil {
		t.Fatal(err)
	}
	cancel()
	done := make(chan error, 1)
	go func() { done <- readSome(200) }()
	eventually(t, "the canceled call is written", func() bool { c, _, _ := store.stored(); return len(c) == 1 })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := readSome(50); err != nil { // surely after the seal
		t.Fatal(err)
	}
	resp.Body.Close()
	r.Close()
	_, events := oneCapture(t, store)
	var recorded int
	for _, e := range events {
		recorded += len(e.Body)
	}
	if kindCount(events)[domain.KindLLMError] != 1 || events[len(events)-1].Kind != domain.KindLLMError || recorded >= read {
		t.Fatalf("recorded %d of %d bytes, kinds %v", recorded, read, kindCount(events))
	}
	if r.used.Load() != 0 {
		t.Fatalf("bytes reserved after the seal: %d", r.used.Load())
	}
}

// upstreamIgnoringCancel streams its body whatever the caller's ctx.
type upstreamIgnoringCancel struct{ upstream }

func (u upstreamIgnoringCancel) Send(_ context.Context, t egress.Target, r egress.Request) (*egress.Response, error) {
	return u.upstream.Send(context.Background(), t, r)
}

// The request body is recorded whole, before the response; its end does
// not seal the call.
func TestRequestBodyEndDoesNotSealCall(t *testing.T) {
	store := newMemStore()
	r := newTestRecorder(t, store, nil, testLimits())
	callModel(t, t.Context(), r, respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader("ok")) }), "alice", lineage, "in")
	r.Close()
	_, events := oneCapture(t, store)
	var sent, received string
	for _, e := range events {
		switch e.Kind {
		case domain.KindLLMRequestBody:
			sent += string(e.Body)
		case domain.KindLLMResponseBody:
			received += string(e.Body)
		}
	}
	if sent != "in" || received != "ok" || events[len(events)-1].Kind != domain.KindLLMResponseBodyEnd || kindCount(events)[domain.KindLLMRequestBodyEnd] != 1 {
		t.Fatalf("sent %q received %q kinds %v", sent, received, kindCount(events))
	}
}

// Over the budget a call in progress stops keeping body, says so, and the
// caller still gets every byte.
func TestBudgetTruncatesCallInProgress(t *testing.T) {
	store := newMemStore()
	limits := testLimits()
	limits.budget = 64
	r := newTestRecorder(t, store, nil, limits)
	payload := strings.Repeat("y", 1000)
	resp, err := post(t, t.Context(), r, respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader(payload)) }))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r.Close()
	if string(got) != payload {
		t.Fatalf("caller got %d bytes", len(got))
	}
	c, events := oneCapture(t, store)
	var recorded int64
	for _, e := range events {
		recorded += int64(len(e.Body))
	}
	if kindCount(events)[domain.KindRecordingError] != 1 || recorded > limits.budget || len(c.Incomplete) != 1 || c.Incomplete[0] != domain.IncompleteTruncated {
		t.Fatalf("recorded %d bytes, incomplete %v, kinds %v", recorded, c.Incomplete, kindCount(events))
	}
	if r.truncated.Load() != 1 {
		t.Fatalf("truncations counted: %d", r.truncated.Load())
	}
}

// While the budget is used up a new call passes through unrecorded; once the
// holder is written, calls are recorded again.
func TestBudgetFullPassesNewCallsThrough(t *testing.T) {
	store := newMemStore()
	limits := testLimits()
	limits.budget = int64(len(`{"q":1}`) + 16) // one call's request and response
	r := newTestRecorder(t, store, nil, limits)
	up := respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader(strings.Repeat("z", 16))) })
	holder, err := post(t, t.Context(), r, up)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadFull(holder.Body, make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	passed, err := post(t, t.Context(), r, up)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(passed.Body); len(got) != 16 {
		t.Fatalf("passed-through call got %d bytes", len(got))
	}
	passed.Body.Close()
	if r.skipped.Load() != 1 {
		t.Fatalf("skipped calls counted: %d", r.skipped.Load())
	}
	io.ReadAll(holder.Body)
	holder.Body.Close()
	eventually(t, "the holder is written and releases the budget", func() bool { return r.used.Load() == 0 })
	callModel(t, t.Context(), r, up, "alice", lineage, `{"q":1}`)
	r.Close()
	if captures, _, _ := store.stored(); len(captures) != 2 {
		t.Fatalf("%d captures, want the holder and the call after it", len(captures))
	}
}

func completeCall(t *testing.T, r *Recorder) {
	t.Helper()
	callModel(t, t.Context(), r, respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader("ok")) }), "alice", lineage, `{"q":1}`)
}

func TestWriteRetriesThenStores(t *testing.T) {
	store := newMemStore()
	failures := 2
	store.fail = func(context.Context, domain.Capture) error {
		store.mu.Lock()
		defer store.mu.Unlock()
		if failures > 0 {
			failures--
			return errors.New("store down")
		}
		return nil
	}
	r := newTestRecorder(t, store, nil, testLimits())
	completeCall(t, r)
	eventually(t, "the call is written", func() bool { c, _, _ := store.stored(); return len(c) == 1 })
	r.Close()
	captures, _, puts := store.stored()
	for id := range captures {
		if puts[id] != 3 {
			t.Fatalf("written after %d attempts, want 3", puts[id])
		}
	}
	if len(captures) != 1 || r.used.Load() != 0 {
		t.Fatalf("%d captures, %d bytes reserved", len(captures), r.used.Load())
	}
}

// A write that keeps failing is retried with a doubling backoff from
// retryMin up to retryMax, and the call is dropped, its budget released,
// once the next retry would end past retryFor. On the bubble's fake clock
// the attempts happen at exactly these offsets, so a loaded host cannot
// shorten the schedule.
func TestWriteGivesUpAfterRetryWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newMemStore()
		var attempts []time.Time
		store.fail = func(context.Context, domain.Capture) error {
			store.mu.Lock()
			defer store.mu.Unlock()
			attempts = append(attempts, time.Now())
			return errors.New("store down")
		}
		limits := testLimits()
		limits.retryFor = 30 * time.Millisecond
		r := newTestRecorder(t, store, nil, limits)
		completeCall(t, r)
		r.writers.Wait() // returns once the call is dropped: Close has not run
		var offsets []time.Duration
		for _, at := range attempts {
			offsets = append(offsets, at.Sub(attempts[0]))
		}
		// Gaps 1, 2, 4, 5, 5, 5, 5 ms; a retry 5 ms after 27 ms would end at
		// 32 ms, past retryFor.
		var want []time.Duration
		for _, ms := range []time.Duration{0, 1, 3, 7, 12, 17, 22, 27} {
			want = append(want, ms*time.Millisecond)
		}
		if !slices.Equal(offsets, want) {
			t.Fatalf("write attempted at %v, want %v", offsets, want)
		}
		if captures, _, _ := store.stored(); len(captures) != 0 {
			t.Fatalf("dropped call stored %+v", captures)
		}
		if r.used.Load() != 0 {
			t.Fatalf("dropped call kept %d bytes of the budget", r.used.Load())
		}
	})
}

// Calls never wait on each other's writes, and Close waits for a stuck write
// at most closeWait, then cancels it.
func TestStuckWriteBlocksNeitherOtherCallsNorClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newMemStore()
		stuck := make(chan context.Context, 1)
		first := true
		store.fail = func(ctx context.Context, _ domain.Capture) error {
			store.mu.Lock()
			block := first
			first = false
			store.mu.Unlock()
			if block {
				stuck <- ctx
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		}
		limits := testLimits()
		limits.closeWait = 50 * time.Millisecond
		r := newTestRecorder(t, store, nil, limits)
		completeCall(t, r)
		ctx := <-stuck
		completeCall(t, r)
		synctest.Wait() // the second call's write has run to its end
		if captures, _, _ := store.stored(); len(captures) != 1 {
			t.Fatalf("%d captures while the first write is stuck, want the second call's", len(captures))
		}
		start := time.Now()
		r.Close()
		if waited := time.Since(start); waited != limits.closeWait {
			t.Fatalf("Close waited %v, want closeWait %v", waited, limits.closeWait)
		}
		if ctx.Err() == nil {
			t.Fatal("stuck write not cancelled after closeWait")
		}
	})
}

func TestCallSealedAfterCloseIsDropped(t *testing.T) {
	store := newMemStore()
	r := newTestRecorder(t, store, nil, testLimits())
	resp, err := post(t, t.Context(), r, respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader("late")) }))
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	io.ReadAll(resp.Body)
	resp.Body.Close()
	if captures, _, _ := store.stored(); len(captures) != 0 || r.used.Load() != 0 {
		t.Fatalf("%d captures after shutdown, %d bytes reserved", len(captures), r.used.Load())
	}
}

// A consent the cache knows is off is read once per call: the call passes
// through and nothing is recorded or written.
func TestRefusedConsentRecordsNothing(t *testing.T) {
	store := newMemStore()
	r := newTestRecorder(t, store, newSwitches(), testLimits())
	var sent []byte
	up := upstream(func(req egress.Request) (*http.Response, error) {
		sent = req.Body
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})
	resp, err := post(t, t.Context(), r, up)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r.Close()
	if string(sent) != `{"q":1}` || string(got) != "ok" {
		t.Fatalf("pass-through changed bytes: %q %q", sent, got)
	}
	if _, _, puts := store.stored(); len(puts) != 0 || r.used.Load() != 0 {
		t.Fatalf("refused user written: %v", puts)
	}
}

// While the cache cannot read consent the call is recorded; the ledger
// decides at write time.
func TestUnknownConsentRecordsForTheStoreToJudge(t *testing.T) {
	store := newMemStore()
	down := newSwitches()
	down.fail(errors.New("preferences down"))
	r := newTestRecorder(t, store, down, testLimits())
	completeCall(t, r)
	r.Close()
	if captures, _, _ := store.stored(); len(captures) != 1 {
		t.Fatalf("%d captures while consent was unknown", len(captures))
	}
}

// Whose call it is comes from the request: a channel probe (no run) and a
// call without an owner pass through untouched; an attempt taken over by
// another process is recorded with its own lineage, no registry needed;
// the run is named by its admit key, the client's id of it.
func TestLineageFromTheRequest(t *testing.T) {
	store := newMemStore()
	r := newTestRecorder(t, store, nil, testLimits())
	up := respond(func() io.ReadCloser { return io.NopCloser(strings.NewReader("ok")) })
	callModel(t, t.Context(), r, up, "alice", egress.Attempt{ChannelID: "probe"}, "probe")
	callModel(t, t.Context(), r, up, "", lineage, "no owner")
	takeover := lineage
	takeover.Branch, takeover.Run = "branch-2", "x-child"
	takeover.Admit = "child"
	callModel(t, t.Context(), r, up, "alice", takeover, "taken over")
	r.Close()
	rows, events := store.runRows("child")
	if captures, _, _ := store.stored(); len(captures) != 1 || len(rows) != 1 {
		t.Fatalf("%d captures, want only the attempt's", len(captures))
	}
	if c := rows[0]; c.UserID != "alice" || c.ThreadID != "tree" {
		t.Fatalf("capture %+v", c)
	}
	for _, e := range events {
		if e.SessionID != "branch-2" || e.RunID != "child" || e.ConnectionID != "child" || e.UserID != "alice" {
			t.Fatalf("event lineage %+v", e.Identity)
		}
	}
}
