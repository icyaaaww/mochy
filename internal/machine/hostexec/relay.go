//go:build darwin || linux || windows

package hostexec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"

	"github.com/mochyai/mochy/internal/machine/proto"
)

// The relay is restated from machine/domain (RelayRequest, RelayHead),
// which this package may not import; the relay tests in machine/app run
// it against hostexec and keep the two in step.
const (
	// maxRelays bounds the model requests in flight on this host.
	maxRelays = 128
	// maxRelayBuffer bounds the response bytes the server has not acked.
	// Reading the upstream pauses beyond it rather than dropping bytes,
	// which would corrupt the stream; the upstream then waits on TCP flow
	// control.
	maxRelayBuffer = 8 << 20
	// relayHeadBytes bounds the response headers, so the head fits in one
	// chunk.
	relayHeadBytes = 64 << 10
	relayRead      = 32 << 10
)

type relayRequest struct {
	Method string `json:"method"`
	URL    string `json:"url"`
}

type relayHead struct {
	Status int         `json:"status,omitempty"`
	Header http.Header `json:"header,omitempty"`
	Err    string      `json:"err,omitempty"`
	Sent   bool        `json:"sent,omitempty"`
	Busy   bool        `json:"busy,omitempty"`
}

// relayTransport sends model requests through the environment's proxy
// settings (HTTPS_PROXY and friends). RoundTrip follows no redirect: the
// server bounded the request to its channel, and a redirect would leave
// it.
func relayTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxResponseHeaderBytes = relayHeadBytes
	return t
}

// startRelay runs c as a relay unless maxRelays are in flight; e.mu is
// held.
func (e *Executor) startRelay(ctx context.Context, cl *call, c proto.Call) {
	if e.relays >= maxRelays {
		head, _ := json.Marshal(relayHead{Busy: true, Err: "too many model requests in flight on this computer"})
		go e.finish(c.ID, head, proto.End{Outcome: proto.OutcomeFailed, Detail: "busy"})
		return
	}
	e.relays++
	cl.relay = true
	go e.relay(ctx, c)
}

// relay sends the request once and streams the head, then the body as it
// is read, within maxRelayBuffer unacked bytes. Its slot is freed by
// finish, with the End.
func (e *Executor) relay(ctx context.Context, c proto.Call) {
	line, body, ok := bytes.Cut(c.Payload, []byte{'\n'})
	var r relayRequest
	if !ok || json.Unmarshal(line, &r) != nil {
		e.finish(c.ID, nil, proto.End{Outcome: proto.OutcomeFailed, Detail: "hostexec: relay payload"})
		return
	}
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { sent.Store(true) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), r.Method, r.URL, bytes.NewReader(body))
	if err != nil {
		e.failRelay(ctx, c.ID, relayHead{Err: err.Error()})
		return
	}
	// Without GetBody the transport cannot resend the request on another
	// connection, which would be a second attempt.
	req.GetBody = nil
	req.Header = http.Header(c.Headers).Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	resp, err := e.http.RoundTrip(req)
	if err != nil {
		e.failRelay(ctx, c.ID, relayHead{Err: err.Error(), Sent: sent.Load()})
		return
	}
	defer resp.Body.Close()
	head, err := json.Marshal(relayHead{Status: resp.StatusCode, Header: resp.Header})
	if err != nil || len(head) > chunkBytes {
		e.failRelay(ctx, c.ID, relayHead{Err: "response headers too large", Sent: true})
		return
	}
	if !e.emit(ctx, c.ID, head) {
		e.finish(c.ID, nil, endOf(ctx, nil))
		return
	}
	buf := make([]byte, relayRead)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 && !e.emit(ctx, c.ID, bytes.Clone(buf[:n])) {
			e.finish(c.ID, nil, endOf(ctx, nil))
			return
		}
		if errors.Is(err, io.EOF) {
			e.finish(c.ID, nil, proto.End{Outcome: proto.OutcomeCompleted})
			return
		}
		if err != nil {
			e.finish(c.ID, nil, endOf(ctx, err))
			return
		}
	}
}

// failRelay ends a relay that got no response: the head says why.
func (e *Executor) failRelay(ctx context.Context, id string, h relayHead) {
	if ctx.Err() != nil {
		e.finish(id, nil, endOf(ctx, nil))
		return
	}
	head, _ := json.Marshal(h)
	e.finish(id, head, proto.End{Outcome: proto.OutcomeFailed, Detail: h.Err})
}

// endOf is the End of a relay stopped by ctx, emit refusal, or broken off by err.
func endOf(ctx context.Context, err error) proto.End {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return proto.End{Outcome: proto.OutcomeTimedOut}
	case ctx.Err() != nil || err == nil:
		return proto.End{Outcome: proto.OutcomeCancelled}
	}
	return proto.End{Outcome: proto.OutcomeFailed, Detail: "response broke off: " + err.Error()}
}

// emit queues data as the call's next chunk once the unacked bytes leave
// room for it; false when ctx ended or the call was dropped first.
func (e *Executor) emit(ctx context.Context, id string, data []byte) bool {
	for {
		e.mu.Lock()
		cl, ok := e.calls[id]
		if !ok || cl.dropped || e.closed {
			e.mu.Unlock()
			return false
		}
		if unacked(cl) == 0 || unacked(cl)+len(data) <= maxRelayBuffer {
			cl.next++
			ch := proto.Chunk{ID: id, Epoch: e.epoch, Seq: cl.next, Data: data}
			cl.unacked = append(cl.unacked, ch)
			if e.send != nil {
				e.send(ch)
			}
			e.mu.Unlock()
			return true
		}
		room := cl.roomCh()
		e.mu.Unlock()
		select {
		case <-room:
		case <-ctx.Done():
			return false
		}
	}
}

func unacked(cl *call) int {
	n := 0
	for _, ch := range cl.unacked {
		n += len(ch.Data)
	}
	return n
}

// roomCh is closed when acked bytes free room; e.mu is held.
func (cl *call) roomCh() <-chan struct{} {
	if cl.room == nil {
		cl.room = make(chan struct{})
	}
	return cl.room
}

// freed wakes a relay waiting for room; e.mu is held.
func (cl *call) freed() {
	if cl.room != nil {
		close(cl.room)
		cl.room = nil
	}
}
