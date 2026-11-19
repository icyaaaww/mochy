package worktest

import (
	"errors"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

var commandCases = []testCase{
	{"WakeBeatsPark", testWakeBeatsPark},
	{"RescheduleRunningReturnsScheduledAt", testRescheduleRunning},
	{"TerminalAndRefs", testTerminalRefs},
	{"EnqueueDedupesLiveOnly", testDedupe},
	{"ConcurrentEnqueueOneLiveItem", testConcurrentEnqueue},
	{"VoidNeverStarted", testVoidUnstarted},
	{"VoidStartedItemRefused", testVoidStarted},
	{"PurgeAfterRetention", testPurge},
	{"NextDueSkipsWhatIsDue", testNextDueFuture},
}

func testWakeBeatsPark(f *fixture) {
	id := f.enqueue("job", "p")
	a := f.acquire(id, "")
	at := f.clock.Now().Add(time.Second)
	if err := f.wake(app.RefID(id), at); err != nil {
		f.Fatalf("Wake running: %v", err)
	}
	if st, err := f.end(a, domain.Outcome{Kind: domain.OutcomeParked}); err != nil || st != domain.Scheduled {
		f.Fatalf("End(Parked) after Wake = %v, %v; want Scheduled", st, err)
	}
	if it, _ := f.get(id); !it.Due().Equal(at) {
		f.Fatalf("Due %v, want the wake time %v", it.Due(), at)
	}
}

// testRescheduleRunning: a Running item rescheduled to at comes back
// Scheduled at at once it ends, and at is the kind's NextDue.
func testRescheduleRunning(f *fixture) {
	k := f.kind("job")
	id := f.enqueue(k, "p")
	a := f.acquire(id, "")
	at := f.clock.Now().Add(time.Hour)
	if err := f.reschedule(app.RefID(id), at); err != nil {
		f.Fatalf("Reschedule running: %v", err)
	}
	if st, err := f.end(a, succeeded()); err != nil || st != domain.Scheduled {
		f.Fatalf("End(Succeeded) after Reschedule = %v, %v; want Scheduled", st, err)
	}
	if it, _ := f.get(id); !it.Due().Equal(at) {
		f.Fatalf("Due %v, want %v", it.Due(), at)
	}
	f.until("NextDue at the rescheduled time", []domain.KindName{k}, 1, func(r app.Round) bool {
		return r.HasNext && r.NextDue.Equal(at)
	})
}

func testTerminalRefs(f *fixture) {
	k := key("ref")
	req := app.EnqueueReq{Kind: "job", Key: k, Payload: []byte("p")}
	id, _, err := f.submitReq(req)
	if err != nil {
		f.Fatalf("Enqueue: %v", err)
	}
	if it, _, err := f.items.Get(f.Context(), app.RefKey("job", k)); err != nil || it.ID() != id {
		f.Fatalf("Get by key = %v, %v; want %s", it.ID(), err, id)
	}
	a := f.acquire(id, "")
	if _, err := f.end(a, succeeded()); err != nil {
		f.Fatalf("End: %v", err)
	}
	now := f.clock.Now()
	for _, c := range []struct {
		name string
		err  error
		want error
	}{
		{"Wake", f.wake(app.RefID(id), now), domain.ErrTerminal},
		{"Reschedule", f.reschedule(app.RefID(id), now), domain.ErrTerminal},
		{"Void", f.void(app.RefID(id)), domain.ErrTerminal},
		{"Wake by key", f.wake(app.RefKey("job", k), now), app.ErrNotFound},
		{"Void by key", f.void(app.RefKey("job", k)), app.ErrNotFound},
		{"Wake unknown id", f.wake(app.RefID("nope"), now), app.ErrNotFound},
		{"bad ref", f.wake(app.ItemRef{}, now), app.ErrInvalidRef},
	} {
		if !errors.Is(c.err, c.want) {
			f.Errorf("%s: err = %v, want %v", c.name, c.err, c.want)
		}
	}
	if _, err := f.end(a, succeeded()); !errors.Is(err, domain.ErrStaleAttempt) {
		f.Errorf("End on a terminal item err = %v, want ErrStaleAttempt", err)
	}
}

// testDedupe: an Enqueue under a live item's key wakes that item, keeping
// its payload; after the item ends the key makes a new item.
func testDedupe(f *fixture) {
	k := key("dd")
	now := f.clock.Now()
	id := f.enqueueAt("job", k, "first", now.Add(time.Hour))
	req := app.EnqueueReq{Kind: "job", Key: k, Payload: []byte("second"), Due: now}
	again, created, err := f.submitReq(req)
	if err != nil || created || again != id {
		f.Fatalf("second Enqueue = %s, %v, %v; want the live %s, not created", again, created, err, id)
	}
	if it, _ := f.get(id); string(it.Payload()) != "first" || !it.Due().Equal(now) {
		f.Fatalf("merged item payload %q due %v; want the first payload, woken to %v", it.Payload(), it.Due(), now)
	}
	if err := f.void(app.RefID(id)); err != nil {
		f.Fatalf("Void: %v", err)
	}
	third, created, err := f.submitReq(req)
	if err != nil || !created || third == id {
		f.Fatalf("Enqueue after terminal = %s, %v, %v; want a new item", third, created, err)
	}
}

func testConcurrentEnqueue(f *fixture) {
	k := key("cc")
	const n = 8
	ids := make([]domain.ItemID, n)
	errs := make([]error, n)
	created := make([]bool, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			req := app.EnqueueReq{Kind: "job", Key: k, Payload: []byte("p"), Due: f.clock.Now()}
			ids[i], created[i], errs[i] = f.submitReq(req)
		})
	}
	wg.Wait()
	made := 0
	for i := range n {
		if errs[i] != nil {
			f.Fatalf("Enqueue %d: %v", i, errs[i])
		}
		if created[i] {
			made++
		}
		if ids[i] != ids[0] {
			f.Fatalf("Enqueue %d returned %s, others %s; want one live item", i, ids[i], ids[0])
		}
	}
	if made != 1 {
		f.Fatalf("%d Enqueues created an item, want 1", made)
	}
}

func testVoidUnstarted(f *fixture) {
	id := f.enqueue("job", "p")
	if err := f.void(app.RefID(id)); err != nil {
		f.Fatalf("Void: %v", err)
	}
	if st := f.state(id); st != domain.Cancelled {
		f.Fatalf("state %v, want Cancelled", st)
	}
	if _, err := f.try(id, ""); !errors.Is(err, domain.ErrTerminal) {
		f.Fatalf("Acquire of a voided item err = %v, want ErrTerminal", err)
	}
}

// testVoidStarted: a Running and a Parked item are refused and left as
// they are; the caller wakes them instead.
func testVoidStarted(f *fixture) {
	running := f.enqueue("job", "p")
	a := f.acquire(running, "")
	parked := f.enqueue("job", "p")
	p := f.acquire(parked, "")
	if _, err := f.end(p, domain.Outcome{Kind: domain.OutcomeParked}); err != nil {
		f.Fatalf("End(Parked): %v", err)
	}
	for _, c := range []struct {
		id   domain.ItemID
		want domain.ItemState
	}{{running, domain.Running}, {parked, domain.Parked}} {
		if err := f.void(app.RefID(c.id)); !errors.Is(err, domain.ErrNotVoidable) {
			f.Fatalf("Void %s err = %v, want ErrNotVoidable", c.id, err)
		}
		if st := f.state(c.id); st != c.want {
			f.Fatalf("refused item %s is %v; want %v", c.id, st, c.want)
		}
	}
	if err := f.wake(app.RefID(parked), f.clock.Now()); err != nil || f.state(parked) != domain.Scheduled {
		f.Fatalf("Wake of the refused parked item: %v, state %v", err, f.state(parked))
	}
	if _, err := f.end(a, succeeded()); err != nil {
		f.Fatalf("End running: %v", err)
	}
}

// testPurge: a terminal item is kept within its retention and deleted
// after it; a live item is never purged.
func testPurge(f *fixture) {
	k := f.kind("job")
	done := f.enqueue(k, "p")
	a := f.acquire(done, "")
	if _, err := f.end(a, succeeded()); err != nil {
		f.Fatalf("End: %v", err)
	}
	live := f.enqueue(k, "p")
	specs := map[domain.KindName]domain.KindSpec{k: f.spec(k)}
	if n, err := f.items.Purge(f.Context(), f.clock.Now(), specs, 1000); err != nil || n != 0 {
		f.Fatalf("Purge within retention = %d, %v; want 0", n, err)
	}
	f.clock.AdvanceTo(f.clock.Now().Add(2 * time.Hour))
	if n, err := f.items.Purge(f.Context(), f.clock.Now(), specs, 1000); err != nil || n != 1 {
		f.Fatalf("Purge after retention = %d, %v; want 1", n, err)
	}
	if _, _, err := f.items.Get(f.Context(), app.RefID(done)); !errors.Is(err, app.ErrNotFound) {
		f.Errorf("purged item: Get err = %v, want ErrNotFound", err)
	}
	if st := f.state(live); st != domain.Scheduled {
		f.Errorf("live item %v after Purge", st)
	}
}

// testNextDueFuture: an item already due that a round left (its FenceKey
// held elsewhere) does not hide the next one due later: NextDue looks past
// now only, so the claim loop arms its timer for the later one.
func testNextDueFuture(f *fixture) {
	k := f.kind("job")
	now := f.clock.Now()
	f.enqueue(k, "due")
	later := now.Add(time.Minute)
	f.enqueueAt(k, "", "p", later)
	f.until("NextDue at the later item", []domain.KindName{k}, 1, func(r app.Round) bool {
		return r.HasNext && r.NextDue.Equal(later)
	})
}
