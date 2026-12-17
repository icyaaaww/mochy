//go:build darwin || linux || windows

package hostexec_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/testkit"
)

type relayHead struct {
	Status     int         `json:"status"`
	Header     http.Header `json:"header"`
	Err        string      `json:"err"`
	Sent       bool        `json:"sent"`
	Busy       bool        `json:"busy"`
	ConnReused bool        `json:"conn_reused"`
	ConnMs     *int64      `json:"conn_ms"`
	WroteMs    *int64      `json:"wrote_ms"`
	HeadMs     *int64      `json:"head_ms"`
}

func relayCall(id, method, url, body string, header http.Header) proto.Call {
	line, _ := json.Marshal(map[string]string{"method": method, "url": url})
	return proto.Call{ID: id, Kind: hostexec.OpHTTPRelay, Payload: append(append(line, '\n'), body...),
		Headers: header, Epoch: 1, TimeoutMS: 20000}
}

// split reads a relay's chunks: the head, the body and the End, skipping any
// leading empty write-progress chunk emitted under protocol 1.4+.
func split(t *testing.T, cs []proto.Chunk) (relayHead, string, proto.End) {
	t.Helper()
	headIdx := 0
	for i, c := range cs {
		if c.Seq != int64(i+1) {
			t.Fatalf("chunk %d has seq %d", i, c.Seq)
		}
	}
	if len(cs) > 1 && len(cs[0].Data) == 0 && cs[0].End == nil {
		headIdx = 1
	}
	var h relayHead
	if err := json.Unmarshal(cs[headIdx].Data, &h); err != nil {
		t.Fatalf("head %q: %v", cs[headIdx].Data, err)
	}
	var body strings.Builder
	for i := headIdx + 1; i < len(cs); i++ {
		body.Write(cs[i].Data)
	}
	return h, body.String(), *cs[len(cs)-1].End
}

// Old TestHTTPStream_StreamsSSEAndPassesStatusAndHeaders and
// ...ErrorStatusAndRedirectPassThrough: method, body and headers reach the
// upstream as sent; the status and headers come back in the head, the body
// as it streams; an error status and a redirect come back as they are.
func TestRelayStreamsStatusHeadersAndBody(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/v1/chat":
			if r.Method != http.MethodPost || string(b) != `{"stream":true}` || r.Header.Get("Authorization") != "Bearer sk-relay" {
				http.Error(w, fmt.Sprintf("got %s %q %q", r.Method, b, r.Header.Get("Authorization")), http.StatusTeapot)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, e := range []string{"data: a\n\n", "data: b\n\n"} {
				io.WriteString(w, e)
				w.(http.Flusher).Flush()
			}
		case "/v1/bad":
			http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
		case "/v1/moved":
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
		}
	}))
	defer up.Close()
	h := newHost(t, t.TempDir(), "boot-1")

	id := callID()
	h.x.Call(relayCall(id, http.MethodPost, up.URL+"/v1/chat", `{"stream":true}`, http.Header{"Authorization": {"Bearer sk-relay"}}))
	head, body, end := split(t, h.sink.ended(t, id))
	if head.Status != 200 || head.Header.Get("Content-Type") != "text/event-stream" || body != "data: a\n\ndata: b\n\n" || end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("head %+v body %q end %+v", head, body, end)
	}

	id = callID()
	h.x.Call(relayCall(id, http.MethodGet, up.URL+"/v1/bad", "", nil))
	if head, body, end := split(t, h.sink.ended(t, id)); head.Status != 401 || !strings.Contains(body, "bad key") || end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("error status: head %+v body %q end %+v", head, body, end)
	}
	id = callID()
	h.x.Call(relayCall(id, http.MethodGet, up.URL+"/v1/moved", "", nil))
	if head, _, _ := split(t, h.sink.ended(t, id)); head.Status != 302 || head.Header.Get("Location") != "https://elsewhere.example/" {
		t.Fatalf("redirect: head %+v", head)
	}
}

// No response: the head carries the error and whether a connection was
// made; a payload that does not parse fails the call with no head.
func TestRelayFailsBeforeTheHead(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot-1")
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	id := callID()
	h.x.Call(relayCall(id, http.MethodGet, closed.URL+"/v1", "", nil))
	head, _, end := split(t, h.sink.ended(t, id))
	if head.Err == "" || head.Sent || end.Outcome != proto.OutcomeFailed {
		t.Fatalf("refused dial: head %+v end %+v", head, end)
	}

	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, _, _ := w.(http.Hijacker).Hijack()
		hj.Close() // connected, then no response
	}))
	defer hang.Close()
	id = callID()
	h.x.Call(relayCall(id, http.MethodPost, hang.URL+"/v1", "x", nil))
	if head, _, end := split(t, h.sink.ended(t, id)); head.Err == "" || !head.Sent || end.Outcome != proto.OutcomeFailed {
		t.Fatalf("dropped after connecting: head %+v end %+v", head, end)
	}

	id = callID()
	h.x.Call(proto.Call{ID: id, Kind: hostexec.OpHTTPRelay, Payload: []byte("no line"), Epoch: 1, TimeoutMS: 5000})
	if cs := h.sink.ended(t, id); len(cs) != 1 || len(cs[0].Data) != 0 || cs[0].End.Outcome != proto.OutcomeFailed {
		t.Fatalf("bad payload: %+v", cs)
	}
}

// Old TestHTTPStream_BodyBreakOffFailsAfterDeliveredBytes and
// ...CloseAndTimeoutStopTheBody: a body that breaks off fails after the
// bytes before the break; a cancel and the timeout stop it.
func TestRelayBodyBreaksOffOrIsStopped(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "partial")
		w.(http.Flusher).Flush()
		if r.URL.Path == "/hang" {
			<-r.Context().Done()
		}
	}))
	defer up.Close()
	h := newHost(t, t.TempDir(), "boot-1")
	id := callID()
	h.x.Call(relayCall(id, http.MethodGet, up.URL+"/break", "", nil))
	if _, body, end := split(t, h.sink.ended(t, id)); body != "partial" || end.Outcome != proto.OutcomeFailed || !strings.Contains(end.Detail, "broke off") {
		t.Fatalf("break-off: body %q end %+v", body, end)
	}

	id = callID()
	h.x.Call(relayCall(id, http.MethodGet, up.URL+"/hang", "", nil))
	waitChunks(t, h, id, 3)
	h.x.Cancel(id)
	if _, body, end := split(t, h.sink.ended(t, id)); body != "partial" || end.Outcome != proto.OutcomeCancelled {
		t.Fatalf("cancel: body %q end %+v", body, end)
	}
	c := relayCall(callID(), http.MethodGet, up.URL+"/hang", "", nil)
	c.TimeoutMS = 300
	h.x.Call(c)
	if _, _, end := split(t, h.sink.ended(t, c.ID)); end.Outcome != proto.OutcomeTimedOut {
		t.Fatalf("timeout: end %+v", end)
	}
}

func waitChunks(t *testing.T, h *host, id string, n int) {
	t.Helper()
	testkit.Eventually(t, fmt.Sprintf("call %s to send %d chunks", id, n), testkit.Patience, func() bool { return len(h.sink.of(id)) >= n })
}

// Old TestHTTPStream_BoundsStreamsInFlight: past the per-client limit a
// relay is refused busy, before anything is sent.
func TestRelayBoundsStreamsInFlight(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)
	h := newHost(t, t.TempDir(), "boot-1")
	var ids []string
	t.Cleanup(func() {
		for _, id := range ids {
			h.x.Cancel(id)
		}
	})
	for range 128 {
		id := callID()
		ids = append(ids, id)
		h.x.Call(relayCall(id, http.MethodGet, up.URL, "", nil))
	}
	for _, id := range ids {
		waitChunks(t, h, id, 2)
	}
	id := callID()
	h.x.Call(relayCall(id, http.MethodGet, up.URL, "", nil))
	if head, _, end := split(t, h.sink.ended(t, id)); !head.Busy || end.Outcome != proto.OutcomeFailed {
		t.Fatalf("over the limit: head %+v end %+v", head, end)
	}
	if n := hits.Load(); n != 128 {
		t.Fatalf("upstream got %d requests, want 128", n)
	}
	h.x.Cancel(ids[0])
	h.sink.ended(t, ids[0])
	id = callID()
	ids = append(ids, id)
	h.x.Call(relayCall(id, http.MethodGet, up.URL, "", nil))
	waitChunks(t, h, id, 2)
	var head relayHead
	headChunk := h.sink.of(id)[0]
	if len(headChunk.Data) == 0 && headChunk.End == nil {
		headChunk = h.sink.of(id)[1]
	}
	if err := json.Unmarshal(headChunk.Data, &head); err != nil || head.Busy || head.Status != 200 {
		t.Fatalf("a freed slot: head %+v %v", head, err)
	}
}

// pattern serves total bytes of a known pattern.
type pattern struct{ total int64 }

func (p *pattern) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	buf := make([]byte, 16<<10)
	for off := int64(0); off < p.total; {
		n := min(int64(len(buf)), p.total-off)
		for i := range n {
			buf[i] = byte((off + i) % 251)
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return
		}
		off += n
	}
}

// Old TestHTTPStream_BackpressureKeepsEveryByte: acks let a relay held at
// 8 MiB unacked go on, and pausing loses or reorders no byte. That the relay
// stops reading at the window is TestHostileRelayUpstream's "body without
// end"; here the window is checked at every pass over the acks.
func TestRelayBackpressureKeepsEveryByte(t *testing.T) {
	const window = 8 << 20
	src := &pattern{total: 3*window + 12345}
	up := httptest.NewServer(src)
	defer up.Close()
	h := newHost(t, t.TempDir(), "boot-1")
	id := callID()
	h.x.Call(relayCall(id, http.MethodGet, up.URL, "", nil))
	testkit.Eventually(t, "the window to fill", testkit.Patience, func() bool { return sent(h.sink.of(id)) >= window-64<<10 })

	var off int64
	acked := 0
	headSeen := false
	for {
		testkit.Eventually(t, "the next chunk", testkit.Patience, func() bool { return len(h.sink.of(id)) > acked })
		cs := h.sink.of(id)
		if unacked := sent(cs) - int(off); unacked > window {
			t.Fatalf("%d unacked bytes, the window is %d", unacked, window)
		}
		for _, c := range cs[acked:] {
			switch {
			case !headSeen && len(c.Data) > 0:
				headSeen = true
			case headSeen:
				for i, b := range c.Data {
					if want := byte((off + int64(i)) % 251); b != want {
						t.Fatalf("byte %d = %d, want %d", off+int64(i), b, want)
					}
				}
				off += int64(len(c.Data))
			}
			h.x.Ack(1, proto.Ack{ID: id, Seq: c.Seq})
			acked++
			if c.End != nil {
				if c.End.Outcome != proto.OutcomeCompleted || off != src.total {
					t.Fatalf("end %+v after %d bytes, want %d", c.End, off, src.total)
				}
				return
			}
		}
	}
}

// sent is the body bytes sent, the head (and any leading progress chunk) excluded.
func sent(cs []proto.Chunk) int {
	n := 0
	headSeen := false
	for _, c := range cs {
		if !headSeen {
			if len(c.Data) > 0 {
				headSeen = true
			}
			continue
		}
		n += len(c.Data)
	}
	return n
}

// A dropped relay stops: the server gave the call up.
func TestRelayDropStopsTheRequest(t *testing.T) {
	stopped := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(stopped)
	}))
	defer up.Close()
	h := newHost(t, t.TempDir(), "boot-1")
	id := callID()
	h.x.Call(relayCall(id, http.MethodGet, up.URL, "", nil))
	waitChunks(t, h, id, 1)
	h.x.Ack(1, proto.Ack{ID: id, Seq: 1, Drop: true})
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the upstream request kept going after the drop")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// endOf with a nil error on a live ctx, or relay emitting against a closed
// Executor, settles as Cancelled rather than dereferencing a nil error.
func TestRelayClosedExecutorDoesNotPanic(t *testing.T) {
	if end := hostexec.EndOf(context.Background(), nil); end.Outcome != proto.OutcomeCancelled {
		t.Fatalf("EndOf(live ctx, nil) = %+v, want %q", end, proto.OutcomeCancelled)
	}
	x, err := hostexec.New(hostexec.Config{
		Dir:    t.TempDir(),
		BootID: "boot-1",
		Shell:  testShell(),
		HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("chunk")),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	x.Close()
	x.RelayForTest(context.Background(), relayCall(callID(), http.MethodPost, "https://example.invalid/v1", "{}", nil))
}

// Closing the Executor while relays are actively streaming cancels their
// upstream requests cleanly without panicking.
func TestRelayCloseWhileStreaming(t *testing.T) {
	var inFlight sync.WaitGroup
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inFlight.Add(1)
		defer inFlight.Done()
		w.Header().Set("Content-Type", "text/event-stream")
		for {
			if _, err := io.WriteString(w, "data: tick\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}))
	defer up.Close()

	h := newHost(t, t.TempDir(), "boot-1")
	const n = 16
	ids := make([]string, n)
	for i := range n {
		ids[i] = callID()
		h.x.Call(relayCall(ids[i], http.MethodGet, up.URL, "", nil))
	}
	for _, id := range ids {
		waitChunks(t, h, id, 2)
	}
	h.x.Close()

	done := make(chan struct{})
	go func() {
		inFlight.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("streaming relays did not stop after Executor.Close")
	}
}

type fakeRelayClock struct {
	mu   sync.Mutex
	now  time.Time
	step time.Duration
}

func (c *fakeRelayClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.now
	c.now = c.now.Add(c.step)
	return t
}

func (c *fakeRelayClock) NewTimer(time.Duration) kernel.Timer {
	panic("unexpected NewTimer")
}

func newVersionedHost(t *testing.T, v proto.Version, clk kernel.Clock) *host {
	t.Helper()
	dir := t.TempDir()
	x, err := hostexec.New(hostexec.Config{Dir: dir, BootID: "boot-1", Shell: testShell(), Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	h := &host{t: t, x: x, sink: newSink(), dir: dir}
	x.Attach(1, v, h.sink.send)
	return h
}

func TestRelayProto14EmitsEmptyWroteChunkBeforeHeadAndStampsTimings(t *testing.T) {
	bodyRead := make(chan struct{})
	releaseHead := make(chan struct{})
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		if hits.Add(1) == 1 {
			close(bodyRead)
			<-releaseHead
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "hello")
	}))
	t.Cleanup(up.Close)

	clk := &fakeRelayClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), step: 15 * time.Millisecond}
	h := newVersionedHost(t, proto.Version{Major: 1, Minor: 4}, clk)

	id := callID()
	h.x.Call(relayCall(id, http.MethodPost, up.URL+"/v1/chat", `{"msg":"hi"}`, nil))

	select {
	case <-bodyRead:
	case <-time.After(testkit.Patience):
		t.Fatal("upstream never read request body")
	}

	// Seq 1 must arrive as an empty progress chunk before upstream sends response headers.
	waitChunks(t, h, id, 1)
	cs := h.sink.of(id)
	if len(cs) != 1 || cs[0].Seq != 1 || len(cs[0].Data) != 0 || cs[0].End != nil {
		t.Fatalf("pre-head chunks = %+v, want single empty progress chunk at seq 1", cs)
	}

	close(releaseHead)
	cs = h.sink.ended(t, id)
	if len(cs) < 3 {
		t.Fatalf("got %d chunks, want progress + head + body/end: %+v", len(cs), cs)
	}
	if cs[0].Seq != 1 || len(cs[0].Data) != 0 || cs[0].End != nil {
		t.Fatalf("chunk 0 = %+v, want empty progress chunk", cs[0])
	}
	var head relayHead
	if err := json.Unmarshal(cs[1].Data, &head); err != nil {
		t.Fatalf("unmarshal head at seq 2: %v (%q)", err, cs[1].Data)
	}
	if head.Status != 200 || head.ConnReused {
		t.Fatalf("first head = %+v, want status=200 conn_reused=false", head)
	}
	if head.ConnMs == nil || head.WroteMs == nil || head.HeadMs == nil {
		t.Fatalf("missing timing fields in head: %+v", head)
	}
	if !(*head.ConnMs <= *head.WroteMs && *head.WroteMs <= *head.HeadMs && *head.HeadMs > 0) {
		t.Fatalf("non-monotonic timings: conn=%d wrote=%d head=%d", *head.ConnMs, *head.WroteMs, *head.HeadMs)
	}
	var body strings.Builder
	for i, c := range cs {
		if c.Seq != int64(i+1) {
			t.Fatalf("chunk %d has seq %d", i, c.Seq)
		}
		if i >= 2 {
			body.Write(c.Data)
		}
	}
	if body.String() != "hello" || cs[len(cs)-1].End.Outcome != proto.OutcomeCompleted {
		t.Fatalf("body=%q end=%+v", body.String(), cs[len(cs)-1].End)
	}

	// Second request on the reused keep-alive connection records ConnReused=true.
	id2 := callID()
	h.x.Call(relayCall(id2, http.MethodPost, up.URL+"/v1/chat", `{"msg":"again"}`, nil))
	cs2 := h.sink.ended(t, id2)
	if len(cs2) < 2 || len(cs2[0].Data) != 0 || cs2[0].End != nil {
		t.Fatalf("second request chunk 0 = %+v, want empty progress chunk", cs2[0])
	}
	var head2 relayHead
	if err := json.Unmarshal(cs2[1].Data, &head2); err != nil {
		t.Fatalf("unmarshal second head: %v", err)
	}
	if !head2.ConnReused {
		t.Fatalf("second head ConnReused=false, want true: %+v", head2)
	}
}

func TestRelayProto14ZeroMsTimingDistinguishableFromUnobserved(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(up.Close)

	clk := &fakeRelayClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), step: 0}
	h := newVersionedHost(t, proto.Version{Major: 1, Minor: 4}, clk)

	id := callID()
	h.x.Call(relayCall(id, http.MethodPost, up.URL+"/v1", `{}`, nil))
	cs := h.sink.ended(t, id)
	var headBytes []byte
	for _, c := range cs {
		if len(c.Data) > 0 {
			headBytes = c.Data
			break
		}
	}
	var head relayHead
	if err := json.Unmarshal(headBytes, &head); err != nil {
		t.Fatalf("unmarshal head: %v", err)
	}
	if head.ConnMs == nil || *head.ConnMs != 0 || head.WroteMs == nil || *head.WroteMs != 0 || head.HeadMs == nil || *head.HeadMs != 0 {
		t.Fatalf("expected explicit 0ms pointers, got %+v (%s)", head, headBytes)
	}
	// Verify an older server decoding only pre-1.4 fields ignores the new omitempty fields cleanly.
	var legacy struct {
		Status int         `json:"status,omitempty"`
		Header http.Header `json:"header,omitempty"`
		Err    string      `json:"err,omitempty"`
		Sent   bool        `json:"sent,omitempty"`
		Busy   bool        `json:"busy,omitempty"`
	}
	if err := json.Unmarshal(headBytes, &legacy); err != nil || legacy.Status != 200 {
		t.Fatalf("legacy decode failed: %+v %v", legacy, err)
	}
}

func TestRelayProto14WroteErrorEmitsNoProgressChunk(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		br := bufio.NewReader(conn)
		for {
			line, err := br.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetLinger(0)
		}
		_ = conn.Close()
	}()

	clk := &fakeRelayClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), step: 10 * time.Millisecond}
	h := newVersionedHost(t, proto.Version{Major: 1, Minor: 4}, clk)

	id := callID()
	h.x.Call(relayCall(id, http.MethodPost, "http://"+ln.Addr().String()+"/v1", strings.Repeat("x", 8<<20), nil))
	cs := h.sink.ended(t, id)
	if len(cs) != 1 || len(cs[0].Data) == 0 || cs[0].End == nil {
		t.Fatalf("expected single failed head chunk with no empty progress chunk, got %+v", cs)
	}
	var head relayHead
	if err := json.Unmarshal(cs[0].Data, &head); err != nil {
		t.Fatalf("unmarshal head: %v", err)
	}
	if head.Err == "" || !head.Sent || head.ConnMs == nil || head.WroteMs != nil || head.HeadMs != nil {
		t.Fatalf("unexpected failed head diagnostics: %+v", head)
	}
}

func TestRelayProto14Early413SkipsProgressChunkWithCleanBody(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	serverDone := make(chan struct{})
	t.Cleanup(func() { close(serverDone) })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		for {
			line, err := br.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 413 Request Entity Too Large\r\nContent-Length: 9\r\nConnection: close\r\n\r\ntoo large")
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		<-serverDone
	}()

	clk := &fakeRelayClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), step: 10 * time.Millisecond}
	h := newVersionedHost(t, proto.Version{Major: 1, Minor: 4}, clk)

	id := callID()
	h.x.Call(relayCall(id, http.MethodPost, "http://"+ln.Addr().String()+"/v1/upload", strings.Repeat("a", 8<<20), nil))
	cs := h.sink.ended(t, id)

	// Seq 1 must be RelayHead directly; no empty progress chunk before or after RelayHead.
	if len(cs) < 2 || len(cs[0].Data) == 0 || cs[0].End != nil {
		t.Fatalf("chunk 0 = %+v, want RelayHead directly without empty progress chunk", cs[0])
	}
	var head relayHead
	if err := json.Unmarshal(cs[0].Data, &head); err != nil {
		t.Fatalf("unmarshal 413 head: %v", err)
	}
	if head.Status != http.StatusRequestEntityTooLarge || head.ConnMs == nil || head.WroteMs != nil || head.HeadMs == nil {
		t.Fatalf("unexpected 413 head: %+v", head)
	}
	var body bytes.Buffer
	for i, c := range cs {
		if c.Seq != int64(i+1) {
			t.Fatalf("chunk %d has seq %d", i, c.Seq)
		}
		if i > 0 && len(c.Data) == 0 && c.End == nil {
			t.Fatalf("late empty progress chunk appeared after RelayHead at seq %d", c.Seq)
		}
		if i > 0 {
			body.Write(c.Data)
		}
	}
	if body.String() != "too large" || cs[len(cs)-1].End.Outcome != proto.OutcomeCompleted {
		t.Fatalf("413 body=%q end=%+v", body.String(), cs[len(cs)-1].End)
	}
}

func TestRelayProto13OmitsProgressChunk(t *testing.T) {
	bodyRead := make(chan struct{})
	releaseHead := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseHead) }) }
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		close(bodyRead)
		<-releaseHead
		_, _ = io.WriteString(w, "v13-ok")
	}))
	t.Cleanup(up.Close)
	t.Cleanup(release)

	clk := &fakeRelayClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), step: 10 * time.Millisecond}
	h := newVersionedHost(t, proto.Version{Major: 1, Minor: 3}, clk)

	id := callID()
	h.x.Call(relayCall(id, http.MethodPost, up.URL+"/v1", `{}`, nil))
	select {
	case <-bodyRead:
	case <-time.After(testkit.Patience):
		t.Fatal("upstream never read request body")
	}
	release()

	cs := h.sink.ended(t, id)
	head, body, end := split(t, cs)
	if head.Status != 200 || body != "v13-ok" || end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("1.3 relay: head=%+v body=%q end=%+v", head, body, end)
	}
	for _, c := range cs {
		if len(c.Data) == 0 && c.End == nil {
			t.Fatalf("1.3 relay emitted unexpected empty progress chunk: %+v", cs)
		}
	}
}

// A panicking RoundTripper is recovered into a failed relay without crashing
// the daemon and releases its relay slot for subsequent requests.
func TestRelayRoundTripPanicRecoversAndFreesSlot(t *testing.T) {
	for _, ver := range []proto.Version{{Major: 1, Minor: 4}, {Major: 1, Minor: 3}} {
		t.Run(fmt.Sprintf("%d.%d", ver.Major, ver.Minor), func(t *testing.T) {
			var shouldPanic atomic.Bool
			shouldPanic.Store(true)
			rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if shouldPanic.Load() {
					panic("boom in transport")
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("recovered-ok")),
					Request:    req,
				}, nil
			})
			x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "boot-1", HTTP: rt})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(x.Close)
			s := newSink()
			x.Attach(1, ver, s.send)

			id1 := callID()
			x.Call(relayCall(id1, http.MethodPost, "http://upstream.test/v1", `{}`, nil))
			head, _, end := split(t, s.ended(t, id1))
			if end.Outcome != proto.OutcomeFailed || !strings.Contains(head.Err, "round trip panic") {
				t.Fatalf("panic relay: head=%+v end=%+v, want OutcomeFailed with panic detail", head, end)
			}

			shouldPanic.Store(false)
			id2 := callID()
			x.Call(relayCall(id2, http.MethodPost, "http://upstream.test/v1", `{}`, nil))
			head2, body2, end2 := split(t, s.ended(t, id2))
			if end2.Outcome != proto.OutcomeCompleted || head2.Status != 200 || body2 != "recovered-ok" {
				t.Fatalf("follow-up relay: head=%+v body=%q end=%+v", head2, body2, end2)
			}
		})
	}
}
