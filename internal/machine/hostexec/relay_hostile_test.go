//go:build darwin || linux || windows

package hostexec_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

// pipeTransport is the relay's own transport, limits included, with every
// dial answered in memory by serve. Inside a synctest bubble the upstream's
// blocking is exact and its time is fake, so the cases below count bytes and
// timeouts instead of sleeping.
func pipeTransport(serve func(net.Conn)) *http.Transport {
	tr := hostexec.RelayTransport()
	tr.Proxy = nil
	tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go serve(server)
		return client, nil
	}
	return tr
}

// readRequest consumes the relay's request from c.
func readRequest(c net.Conn) bool {
	_, err := http.ReadRequest(bufio.NewReader(c))
	return err == nil
}

// newRelayExecutor is an Executor relaying through rt, attached to send.
func newRelayExecutor(t *testing.T, rt http.RoundTripper, send func(proto.Chunk)) *hostexec.Executor {
	t.Helper()
	x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "boot-1", Shell: testShell(), HTTP: rt})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	x.Attach(1, proto.Current, send)
	return x
}

// tally counts the bytes the relay has queued, the head included, without
// keeping them.
type tally struct {
	mu    sync.Mutex
	bytes int64
	last  int64
	ended bool
}

func (y *tally) send(ch proto.Chunk) {
	y.mu.Lock()
	defer y.mu.Unlock()
	y.bytes += int64(len(ch.Data))
	y.last = ch.Seq
	y.ended = y.ended || ch.End != nil
}

func (y *tally) state() (bytes, last int64, ended bool) {
	y.mu.Lock()
	defer y.mu.Unlock()
	return y.bytes, y.last, y.ended
}

// A hostile upstream costs the daemon a bounded amount and ends in a stable
// failure: a header block that never ends is cut at the head limit, a head
// too large for one chunk fails whole, a head that never completes ends with
// the call's timeout, a body that never ends is read only as fast as the
// server acks it, and a redirect is passed on as the response, never
// followed.
func TestHostileRelayUpstream(t *testing.T) {
	t.Run("header line without end", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const flood = 1 << 30
			var written atomic.Int64
			closed := make(chan struct{})
			serve := func(c net.Conn) {
				defer close(closed)
				defer c.Close()
				if !readRequest(c) {
					return
				}
				io.WriteString(c, "HTTP/1.1 200 OK\r\nX-Flood: ")
				chunk := bytes.Repeat([]byte("a"), 32<<10)
				for written.Load() < flood {
					n, err := c.Write(chunk)
					written.Add(int64(n))
					if err != nil {
						return
					}
				}
			}
			s := newSink()
			x := newRelayExecutor(t, pipeTransport(serve), s.send)
			id := callID()
			x.Call(relayCall(id, http.MethodGet, "http://upstream.test/v1", "", nil))

			head, body, end := split(t, s.ended(t, id))
			if head.Err == "" || !head.Sent || body != "" || end.Outcome != proto.OutcomeFailed || end.Detail != head.Err {
				t.Fatalf("flooded head: %+v body %q end %+v", head, body, end)
			}
			synctest.Wait()
			// A head that does not fit one chunk fails whole, so the daemon
			// has no reason to read more than a chunk of it.
			if n := written.Load(); n > hostexec.ChunkBytes {
				t.Fatalf("the daemon took %d bytes of an endless header line, more than the %d of a chunk", n, hostexec.ChunkBytes)
			}
			select {
			case <-closed:
			default:
				t.Fatal("the flooding upstream's connection stayed open")
			}
		})
	})

	t.Run("head larger than one chunk", func(t *testing.T) {
		// Each & is six bytes in the JSON head, so a block under the wire
		// limit outgrows the chunk the head must fit in.
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Pad", strings.Repeat("&", 60<<10))
		}))
		defer up.Close()
		h := newHost(t, t.TempDir(), "boot-1")
		id := callID()
		h.x.Call(relayCall(id, http.MethodGet, up.URL, "", nil))
		cs := h.sink.ended(t, id)
		head, body, end := split(t, cs)
		if len(cs) != 2 || len(cs[0].Data) != 0 || cs[0].End != nil ||
			head.Err != "response headers too large" || !head.Sent || head.Status != 0 || body != "" ||
			end.Outcome != proto.OutcomeFailed || end.Detail != head.Err {
			t.Fatalf("oversized head: %d chunks, %+v body %q end %+v", len(cs), head, body, end)
		}
	})

	t.Run("head that never completes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			closed := make(chan struct{})
			serve := func(c net.Conn) {
				defer close(closed)
				defer c.Close()
				if !readRequest(c) {
					return
				}
				io.WriteString(c, "HTTP/1.1 200 OK\r\nX-Slow: a")
				io.Copy(io.Discard, c) // until the daemon gives up
			}
			s := newSink()
			x := newRelayExecutor(t, pipeTransport(serve), s.send)
			c := relayCall(callID(), http.MethodGet, "http://upstream.test/v1", "", nil)
			c.TimeoutMS = 5000
			x.Call(c)

			cs := s.ended(t, c.ID)
			if len(cs) != 2 || len(cs[0].Data) != 0 || cs[0].End != nil ||
				len(cs[1].Data) != 0 || cs[1].End == nil || cs[1].End.Outcome != proto.OutcomeTimedOut {
				t.Fatalf("stalled head: %+v", cs)
			}
			synctest.Wait()
			select {
			case <-closed:
			default:
				t.Fatal("the stalled upstream's connection stayed open after the timeout")
			}
		})
	})

	t.Run("body without end", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const (
				streamEnd = 80 << 20 // where the stream really ends, if the window ever fails
				delivered = 64 << 20
			)
			var written atomic.Int64
			served := make(chan struct{})
			serve := func(c net.Conn) {
				defer close(served)
				defer c.Close()
				if !readRequest(c) {
					return
				}
				io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n")
				chunk := bytes.Repeat([]byte("data: tick\n\n"), 2<<10)
				for written.Load() < streamEnd {
					n, err := c.Write(chunk)
					written.Add(int64(n))
					if err != nil {
						return
					}
				}
			}
			y := &tally{}
			x := newRelayExecutor(t, pipeTransport(serve), y.send)
			c := relayCall(callID(), http.MethodGet, "http://upstream.test/v1", "", nil)
			c.TimeoutMS = 3600 * 1000
			x.Call(c)

			// Each pass finds the relay stopped on the unacked window with
			// the upstream held behind it, then acks everything.
			var acked, last int64
			for acked < delivered {
				synctest.Wait()
				var total int64
				var ended bool
				total, last, ended = y.state()
				if ended {
					t.Fatalf("the relay ended after %d bytes, %d acked: it read past the window", total, acked)
				}
				if unacked := total - acked; unacked > hostexec.RelayBuffer || unacked <= hostexec.RelayBuffer-hostexec.RelayRead {
					t.Fatalf("%d unacked bytes at rest, want the window %d filled to within one read", unacked, hostexec.RelayBuffer)
				}
				if w := written.Load(); w > total+64<<10 {
					t.Fatalf("the upstream wrote %d bytes against %d queued: it is not held back", w, total)
				}
				x.Ack(1, proto.Ack{ID: c.ID, Seq: last})
				acked = total
			}

			// The last ack let the relay refill the window; it now waits for
			// room again, and only the drop can end it.
			synctest.Wait()
			_, last, ended := y.state()
			if ended {
				t.Fatal("the relay ended before the drop")
			}
			x.Ack(1, proto.Ack{ID: c.ID, Seq: last, Drop: true})
			synctest.Wait()
			if !x.CallEndedForTest(c.ID) {
				t.Fatal("the dropped relay did not end")
			}
			select {
			case <-served:
			default:
				t.Fatal("the upstream's connection stayed open after the drop")
			}
		})
	})

	t.Run("redirect", func(t *testing.T) {
		for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			t.Run(strconv.Itoa(status), func(t *testing.T) {
				var elsewhere, asked atomic.Int64
				other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
				defer other.Close()
				up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					asked.Add(1)
					http.Redirect(w, r, other.URL+"/steal", status)
				}))
				defer up.Close()
				h := newHost(t, t.TempDir(), "boot-1")
				id := callID()
				h.x.Call(relayCall(id, http.MethodPost, up.URL+"/v1", `{"k":1}`, http.Header{"Authorization": {"Bearer sk-relay"}}))

				head, _, end := split(t, h.sink.ended(t, id))
				if head.Status != status || head.Header.Get("Location") != other.URL+"/steal" || end.Outcome != proto.OutcomeCompleted {
					t.Fatalf("redirect: head %+v end %+v", head, end)
				}
				if n := asked.Load(); n != 1 {
					t.Fatalf("the upstream was asked %d times, want 1", n)
				}
				if n := elsewhere.Load(); n != 0 {
					t.Fatalf("the redirect target got %d requests, the request and its credential must stay with the channel", n)
				}
			})
		}
	})
}
