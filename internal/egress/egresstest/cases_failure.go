package egresstest

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/egress"
)

// maybeSentSound injects one failure at each stage a provider can tell
// apart; Resolving shares Connecting's verdict (domain.ClassifyDirectFailure)
// and is checked in data/dial_test.go. Wherever NotSent(err) holds, the
// upstream must have seen nothing.
func maybeSentSound(t *testing.T, p Provider) {
	t.Run("NotStarted", func(t *testing.T) {
		s, tg := p.New(t)
		_, err := send(t, t.Context(), s, tg, request("ftp://127.0.0.1/model"))
		wantError(t, err, egress.KindBlocked, false, egress.ReasonInvalidRequest)
	})
	t.Run("Connecting", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		url := "http://" + l.Addr().String() + "/v1"
		l.Close()
		s, tg := p.New(t)
		_, err = send(t, t.Context(), s, tg, request(url))
		wantPreDial(t, p, err)
	})
	t.Run("ConnAcquired", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				c.Close()
			}
		}()
		s, tg := p.New(t)
		_, err = send(t, t.Context(), s, tg, request("http://"+l.Addr().String()+"/v1"))
		wantError(t, err, egress.KindInterrupted, true, "")
	})
	t.Run("RequestWrittenNoInternalRetry", func(t *testing.T) {
		u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				c.Close()
			}
		})
		s, tg := p.New(t)
		_, err := send(t, t.Context(), s, tg, request(u.URL))
		wantError(t, err, egress.KindInterrupted, true, "")
		if n := u.hits.Load(); n != 1 {
			t.Fatalf("upstream hits = %d, want exactly 1", n)
		}
	})
	t.Run("HeadReceived", func(t *testing.T) { cutBody(t, p, "") })
	t.Run("Streaming", func(t *testing.T) { cutBody(t, p, "partial-") })
}

// wantPreDial: no connection could exist. A PreciseFailure provider must
// prove it; any other provider must still return an *egress.Error.
func wantPreDial(t *testing.T, p Provider, err error) {
	t.Helper()
	if p.NotApplicable.Has(t, "PreciseFailure", p.Caps.PreciseFailure) {
		wantError(t, err, egress.KindUnreachable, false, "")
		return
	}
	var e *egress.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *egress.Error", err)
	}
}

// cutBody sends the head promising more body than it writes, then drops
// the connection. Body must yield the written prefix, then Interrupted.
func cutBody(t *testing.T, p Provider, prefix string) {
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(200)
		w.Write([]byte(prefix))
		w.(http.Flusher).Flush()
	})
	s, tg := p.New(t)
	resp, err := send(t, t.Context(), s, tg, request(u.URL))
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	got, err := readAll(resp)
	if !bytes.Equal(got, []byte(prefix)) {
		t.Fatalf("body = %q, want prefix %q", got, prefix)
	}
	wantError(t, err, egress.KindInterrupted, true, "")
}

func notReadyNotSent(t *testing.T, p Provider) {
	p.NotApplicable.Need(t, "NotReady", p.NotReady != nil)
	for _, c := range p.NotReady(t) {
		t.Run(c.Name, func(t *testing.T) {
			u := newUpstream(t, chunkedHandler)
			if r := c.Sender.Ready(t.Context(), c.Target); r.OK || r.Reason != c.Reason {
				t.Fatalf("Ready = %+v, want not ready %q", r, c.Reason)
			}
			_, err := send(t, t.Context(), c.Sender, c.Target, request(u.URL))
			wantError(t, err, egress.KindNotReady, false, c.Reason)
			if n := u.accepts.Load(); n != 0 {
				t.Fatalf("upstream accepts = %d, want 0", n)
			}
		})
	}
}

func blockPrivateNetworks(t *testing.T, p Provider) {
	if p.Blocking == nil {
		t.Fatal("Caps.PrivateBlock without Provider.Blocking")
	}
	u := newUpstream(t, chunkedHandler)
	port := u.URL[strings.LastIndex(u.URL, ":"):]
	urls := []string{u.URL, "http://localhost" + port, "http://10.0.0.1:9/v1", "http://169.254.169.254/latest"}
	for _, url := range urls {
		s, tg := p.Blocking(t)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		_, err := send(t, ctx, s, tg, request(url))
		cancel()
		wantError(t, err, egress.KindBlocked, false, egress.ReasonPrivateNetwork)
	}
	if n := u.accepts.Load(); n != 0 {
		t.Fatalf("loopback upstream accepts = %d, want 0", n)
	}
}
