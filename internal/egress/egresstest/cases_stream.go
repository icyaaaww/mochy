package egresstest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// disconnectWithin bounds how long upstream may wait to see a disconnect.
const disconnectWithin = 2 * time.Second

var chunks = []string{"data: one\n\n", "data: two\n\n", "data: three\n\n"}

func chunkedHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, c := range chunks {
		io.WriteString(w, c)
		w.(http.Flusher).Flush()
	}
}

func streamsInOrder(t *testing.T, p Provider) {
	u := newUpstream(t, chunkedHandler)
	s, tg := p.New(t)
	resp, err := send(t, t.Context(), s, tg, request(u.URL))
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	got, err := readAll(resp)
	if err != nil || string(got) != chunksJoined() || resp.Status != 200 {
		t.Fatalf("status %d body %q err %v", resp.Status, got, err)
	}
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("header not passed through: %v", resp.Header)
	}
}

func chunksJoined() string {
	var b bytes.Buffer
	for _, c := range chunks {
		b.WriteString(c)
	}
	return b.String()
}

func nonSuccessIsResponse(t *testing.T, p Provider) {
	for _, status := range []int{429, 500} {
		body := fmt.Sprintf(`{"error":{"code":%d}}`, status)
		u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(status)
			io.WriteString(w, body)
		})
		s, tg := p.New(t)
		resp, err := send(t, t.Context(), s, tg, request(u.URL))
		if err != nil {
			t.Fatalf("%d: Send err = %v, want Response", status, err)
		}
		got, err := readAll(resp)
		if err != nil || resp.Status != status || string(got) != body || resp.Header.Get("Retry-After") != "3" {
			t.Fatalf("%d: got %d %q err %v", status, resp.Status, got, err)
		}
	}
}

// waitingHandler writes one chunk and waits for the client to go away,
// closing gone when it does.
func waitingHandler(gone chan<- struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(gone)
		case <-time.After(10 * time.Second):
		}
	}
}

func waitGone(t *testing.T, gone <-chan struct{}) {
	t.Helper()
	select {
	case <-gone:
	case <-time.After(disconnectWithin):
		t.Fatal("upstream did not see the disconnect")
	}
}

func cancelMidBody(t *testing.T, p Provider) {
	gone := make(chan struct{})
	u := newUpstream(t, waitingHandler(gone))
	s, tg := p.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resp, err := send(t, ctx, s, tg, request(u.URL))
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	var last error
	for chunk, err := range resp.Body {
		if err != nil {
			last = err
			break
		}
		if len(chunk) > 0 {
			cancel()
		}
	}
	if !errors.Is(last, context.Canceled) {
		t.Fatalf("Body ended with %v, want ctx.Err()", last)
	}
	waitGone(t, gone)
}

func breakReleases(t *testing.T, p Provider) {
	gone := make(chan struct{})
	u := newUpstream(t, waitingHandler(gone))
	s, tg := p.New(t)
	resp, err := send(t, t.Context(), s, tg, request(u.URL))
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	for _, err := range resp.Body {
		if err != nil {
			t.Fatalf("Body: %v", err)
		}
		break
	}
	waitGone(t, gone)
}

func concurrentIndependent(t *testing.T, p Provider) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		for i := range 3 {
			fmt.Fprintf(w, "%s#%d;", b, i)
			w.(http.Flusher).Flush()
		}
	})
	s, tg := p.New(t)
	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for i := range 50 {
		wg.Go(func() {
			r := request(u.URL)
			r.Body = fmt.Appendf(nil, "req-%d", i)
			resp, err := s.Send(t.Context(), tg, r)
			if err != nil {
				errs <- err
				return
			}
			got, err := readAll(resp)
			want := fmt.Sprintf("%s#0;%s#1;%s#2;", r.Body, r.Body, r.Body)
			if err != nil || string(got) != want {
				errs <- fmt.Errorf("request %d: got %q err %v", i, got, err)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
