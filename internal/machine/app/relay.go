package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// RelayCall is one model HTTP request sent from Owner's Machine. Caller is
// the requester's lease: the call aborts once it is lost. Header carries
// the credential; it is sealed while the call is queued.
type RelayCall struct {
	Owner    kernel.OwnerID
	Machine  kernel.MachineID
	Caller   kernel.LeaseRef
	Request  domain.RelayRequest
	Header   http.Header
	Deadline time.Time
}

// Relayed is a relayed response whose head arrived. Body yields the bytes
// in order, ends with a *domain.RelayError when the exchange broke off,
// and must be drained or broken out of; ctx ending stops it too.
type Relayed struct {
	Status int
	Header http.Header
	Body   iter.Seq2[[]byte, error]
}

const (
	relayPhaseStarting int32 = iota // start has not entered a remote route yet, or is inside startLocal
	relayPhaseOnline                // online local or remote call: cancel always detaches asynchronously
	relayPhaseGrace                 // reconnect-grace call (route.Wait): pre-head cancel checks WasDispatched in DB
)

// Relay sends c from the machine and returns once the response head
// arrives. Before a call is made it fails with the machine's errors
// (domain.ErrNotOwner, ErrMachineRevoked, ErrMachineOffline,
// ErrCapabilityMissing); after it with a *domain.RelayError, or ctx's
// error. Each Relay is a new call: nothing is retried.
func (s *Service) Relay(ctx context.Context, c RelayCall) (*Relayed, error) {
	payload, err := domain.EncodeRelay(c.Request)
	if err != nil {
		return nil, err
	}
	callID := relayCallID()
	var (
		phase         atomic.Int32
		headReceived  atomic.Bool
		notDispatched atomic.Bool
	)
	rctx, stop := context.WithCancel(ctx)
	chunks := make(chan relayChunk)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		var started, canceled bool
		cancelCall := func() {
			canceled = true
			if phase.Load() == relayPhaseGrace && !headReceived.Load() && ctx.Err() != nil {
				dctx, done := s.cancelContext(ctx, cancelTimeout)
				nd, send, machine, cerr := s.cancelCallRecord(dctx, callID)
				done()
				if cerr != nil {
					slog.WarnContext(ctx, "machine: cancel relay before head", "call_id", callID, "err", cerr)
					return
				}
				if nd {
					notDispatched.Store(true)
				}
				if send {
					go s.sendCancelDetached(context.WithoutCancel(ctx), machine, callID)
				}
				return
			}
			go s.cancelDetached(context.WithoutCancel(ctx), callID)
		}
		deliveredEnd := s.pumpRelay(rctx, InvokeRequest{Owner: c.Owner, Machine: c.Machine, CallID: callID,
			Op: domain.Op{Kind: domain.OpHTTPRelay, Payload: payload}, Headers: c.Header, Caller: c.Caller,
			Deadline: c.Deadline}, chunks, invokeOpt{
			onRoute: func(waitGrace bool) {
				if waitGrace {
					phase.Store(relayPhaseGrace)
				} else {
					phase.Store(relayPhaseOnline)
				}
			},
			onStart:  func() { started = true },
			onCancel: cancelCall,
		})
		if !canceled && !deliveredEnd && started && phase.Load() == relayPhaseGrace && !headReceived.Load() && ctx.Err() != nil {
			cancelCall()
		}
	}()
	head, err := relayHead(rctx, chunks, &headReceived)
	if err != nil {
		stop()
		ctxCanceled := ctx.Err() != nil && (err == context.Cause(ctx) || errors.Is(err, ctx.Err()))
		if ctxCanceled && phase.Load() == relayPhaseGrace {
			<-pumpDone
			if notDispatched.Load() {
				return nil, &domain.RelayError{Path: true, Sent: false, Detail: "machine did not reconnect before deadline"}
			}
		}
		return nil, err
	}
	return &Relayed{Status: head.Status, Header: head.Header, Body: relayBody(rctx, stop, chunks)}, nil
}

// relayChunk is one item of the call's stream; ok is false once it ended.
type relayChunk struct {
	ch  domain.BodyChunk
	err error
}

// pumpRelay runs the call on its own goroutine, so a reader that stops
// reading, or whose ctx ends, never strands it: ctx ending stops the
// pump, and invoke owns cancelling the call if it leaves before End.
func (s *Service) pumpRelay(ctx context.Context, req InvokeRequest, out chan<- relayChunk, opt invokeOpt) (deliveredEnd bool) {
	defer close(out)
	for ch, err := range s.invoke(ctx, req, opt) {
		select {
		case out <- relayChunk{ch, err}:
			if ch.End != nil {
				deliveredEnd = true
			}
		case <-ctx.Done():
			return false
		}
		if err != nil || ch.End != nil {
			return deliveredEnd
		}
	}
	return deliveredEnd
}

// relayHead reads chunks until the head: the first one with data.
func relayHead(ctx context.Context, chunks <-chan relayChunk, headReceived *atomic.Bool) (domain.RelayHead, error) {
	for {
		var c relayChunk
		var ok bool
		select {
		case c, ok = <-chunks:
		case <-ctx.Done():
			return domain.RelayHead{}, context.Cause(ctx)
		}
		switch {
		case !ok:
			return domain.RelayHead{}, unfinished(ctx)
		case c.err != nil:
			if ctx.Err() != nil && errors.Is(c.err, ctx.Err()) {
				return domain.RelayHead{}, context.Cause(ctx)
			}
			return domain.RelayHead{}, c.err
		case len(c.ch.Data) > 0:
			headReceived.Store(true)
			return parseHead(c.ch.Data)
		case c.ch.End != nil:
			return domain.RelayHead{}, domain.RelayFailure(*c.ch.End, false)
		}
	}
}

func parseHead(data []byte) (domain.RelayHead, error) {
	var h domain.RelayHead
	if err := json.Unmarshal(data, &h); err != nil {
		return h, &domain.RelayError{Sent: true, Detail: fmt.Sprintf("response head: %v", err)}
	}
	switch {
	case h.Busy:
		return h, &domain.RelayError{Path: true, Busy: true, Detail: h.Err}
	case h.Err != "":
		return h, &domain.RelayError{Sent: h.Sent, Detail: h.Err}
	case h.Status < 100 || h.Status > 999:
		return h, &domain.RelayError{Sent: true, Detail: fmt.Sprintf("response status %d", h.Status)}
	}
	return h, nil
}

// relayBody yields the chunks after the head. It is one pass: leaving it,
// or ctx ending, stops the call.
func relayBody(ctx context.Context, stop context.CancelFunc, chunks <-chan relayChunk) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		defer stop()
		for {
			var c relayChunk
			var ok bool
			select {
			case c, ok = <-chunks:
			case <-ctx.Done():
				yield(nil, context.Cause(ctx))
				return
			}
			switch {
			case !ok:
				yield(nil, unfinished(ctx))
				return
			case c.err != nil:
				yield(nil, c.err)
				return
			}
			if len(c.ch.Data) > 0 && !yield(c.ch.Data, nil) {
				return
			}
			if c.ch.End != nil {
				if err := domain.RelayFailure(*c.ch.End, true); err != nil {
					yield(nil, err)
				}
				return
			}
		}
	}
}

// unfinished is why a stream closed before its End: ctx ended.
func unfinished(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return &domain.RelayError{Sent: true, Detail: "the call ended without an outcome"}
}

func relayCallID() domain.CallID {
	b := make([]byte, 16)
	rand.Read(b)
	return domain.CallID("hr" + hex.EncodeToString(b))
}
