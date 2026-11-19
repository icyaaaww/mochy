// Package webtest is the contract suite for tools.Web providers. Search
// providers implement Fixture and call RunSearcher; fetch providers call
// RunFetcher. The suite owns the fake upstreams, the driving and the asserts.
package webtest

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/tools/web"
)

// Fixture encodes responses in one search backend's wire format.
type Fixture interface {
	EncodeHits(hits []web.SearchHit) (status int, contentType string, body []byte)
	Malformed() (status int, contentType string, body []byte)
	ServerError() (status int, contentType string, body []byte)
}

const (
	// cancelBudget is how soon a call must return after its ctx is cancelled.
	cancelBudget = 100 * time.Millisecond
	// settle bounds the wait for goroutines to wind down after a call.
	settle = 2 * time.Second
	// concurrency is the number of simultaneous calls in the race cases.
	concurrency = 50
)

func wantKind(t *testing.T, err error, want web.ErrorKind) {
	t.Helper()
	var we *web.Error
	if !errors.As(err, &we) {
		t.Fatalf("err = %v, want *web.Error with kind %v", err, want)
	}
	if we.Kind != want {
		t.Fatalf("kind = %v, want %v (err %v)", we.Kind, want, err)
	}
}

// waitGoroutines fails unless the goroutine count drops to base within
// settle. Server and transport goroutines exit asynchronously, so it polls.
func waitGoroutines(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(settle)
	for {
		n := runtime.NumGoroutine()
		if n <= base {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			buf = buf[:runtime.Stack(buf, true)]
			t.Fatalf("goroutines = %d, want <= %d after cancel\n%s", n, base, buf)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// returnsPromptly cancels the call started by run once the upstream has
// received it, then checks the cancel guarantee: the call returns within
// cancelBudget with an error satisfying errors.Is(err, context.Canceled).
func returnsPromptly(t *testing.T, received <-chan struct{}, cancel func(), done <-chan error) {
	t.Helper()
	select {
	case <-received:
	case <-time.After(settle):
		t.Fatal("upstream never received the request")
	}
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if el := time.Since(start); el > cancelBudget {
			t.Errorf("returned %v after cancel, want <= %v", el, cancelBudget)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want errors.Is context.Canceled", err)
		}
	case <-time.After(settle):
		t.Fatal("call did not return after cancel")
	}
}
