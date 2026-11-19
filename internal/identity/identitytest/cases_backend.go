package identitytest

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

func backendUnavailableUndetermined(t *testing.T, e Env) {
	e.NotApplicable.Need(t, "Break", e.Break != nil)
	token := e.Issue(t)
	e.Break(t)
	expect(t, "backend down", authenticate(e.Provider, withBearer(e.Request(), token)), "undetermined")
}

func errorClassificationClosed(t *testing.T, e Env) {
	token := e.Issue(t)
	for name, r := range failingRequests(t, e, token) {
		if o := authenticate(e.Provider, r); o.class() == "unclassified" || o.class() == "ok" {
			t.Fatalf("%s: got %s (err %v), want exactly one sentinel", name, o.class(), o.err)
		}
	}
}

// cancelBound is how soon a provider must return once its ctx ends.
const cancelBound = 100 * time.Millisecond

func ctxCancelPrompt(t *testing.T, e Env) {
	token := e.Issue(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	ext, err := e.Provider.Authenticate(ctx, withBearer(e.Request(), token))
	if d := time.Since(start); d > cancelBound {
		t.Fatalf("cancelled ctx: returned after %v, want within %v", d, cancelBound)
	}
	expect(t, "cancelled ctx", outcome{ext, err}, "undetermined")

	if !e.NotApplicable.Has(t, "Stall", e.Stall != nil) {
		return
	}
	e.Stall(t)
	ctx, cancel = context.WithCancel(context.Background())
	done := make(chan outcome, 1)
	go func() {
		ext, err := e.Provider.Authenticate(ctx, withBearer(e.Request(), token))
		done <- outcome{ext, err}
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case o := <-done:
		expect(t, "cancelled mid-call", o, "undetermined")
	case <-time.After(cancelBound):
		t.Fatalf("stalled call did not return within %v of cancellation", cancelBound)
	}
}

func concurrentSafe(t *testing.T, e Env) {
	token := e.Issue(t)
	build := []func() *http.Request{
		func() *http.Request { return withBearer(e.Request(), token) },
		func() *http.Request { return withBearer(e.Request(), tamper(token)) },
		e.Request,
	}
	for _, b := range e.Invalid {
		build = append(build, func() *http.Request { return b(t) })
	}
	const n = 100
	reqs := make([]*http.Request, n)
	want := make([]string, n)
	for i := range n {
		reqs[i] = build[i%len(build)]()
		want[i] = authenticate(e.Provider, reqs[i].Clone(context.Background())).key()
	}
	got := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { got[i] = authenticate(e.Provider, reqs[i]).key() })
	}
	wg.Wait()
	for i := range n {
		if got[i] != want[i] {
			t.Fatalf("request %d: concurrent %s, serial %s", i, got[i], want[i])
		}
	}
}

func crossInstance(t *testing.T, e Env) {
	e.NotApplicable.Need(t, "Other", e.Other != nil)
	token := e.Issue(t)
	a := authenticate(e.Provider, withBearer(e.Request(), token))
	expect(t, "issuing instance", a, "ok")
	b := authenticate(e.Other, withBearer(e.Request(), token))
	expect(t, "other instance", b, "ok")
	if a.key() != b.key() {
		t.Fatalf("instances disagree: %s vs %s", a.key(), b.key())
	}
}

func logoutRevokes(t *testing.T, e Env) {
	e.NotApplicable.Need(t, "Logout", e.Logout != nil)
	token := e.Issue(t)
	other := e.Provider
	if e.NotApplicable.Has(t, "Other", e.Other != nil) {
		other = e.Other
	}
	expect(t, "before logout", authenticate(other, withBearer(e.Request(), token)), "ok")
	e.Logout(t, token)
	expect(t, "after logout", authenticate(other, withBearer(e.Request(), token)), "rejected")
}
