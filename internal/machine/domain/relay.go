package domain

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// OpHTTPRelay sends one model HTTP request from the machine and streams
// its response back: the first non-empty body chunk is the RelayHead (under
// protocol 1.4+, an empty progress chunk may precede it once the request is
// written), the rest the response body as it arrives. The request headers,
// the credential included, travel as the call's headers, sealed while queued.
const OpHTTPRelay OpKind = "httprelay.request"

// RelayMaxDuration bounds a relayed exchange whose caller set no deadline:
// a call needs one, and no model response streams longer.
const RelayMaxDuration = time.Hour

// RelayHeadBytes bounds the response headers the daemon accepts, so the
// head fits in one chunk.
const RelayHeadBytes = 64 << 10

// RelayMaxHeaderBytes bounds the request headers a relayed request sends.
const RelayMaxHeaderBytes = 64 << 10

// RelayBodyBudget is the largest request body a call frame of
// maxMessageBytes carries: the frame is JSON, so the payload is base64,
// and the headers and envelope get what is left.
func RelayBodyBudget(maxMessageBytes int64) int64 {
	return maxMessageBytes*3/4 - 64<<10
}

// RelayRequest is what the daemon sends: the method and URL on the first
// line, as JSON, and the body after it as is, so the body is encoded once.
type RelayRequest struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	Body   []byte `json:"-"`
}

// EncodeRelay lays r out as the op payload.
func EncodeRelay(r RelayRequest) ([]byte, error) {
	line, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return append(append(line, '\n'), r.Body...), nil
}

// RelayTiming holds optional daemon-measured relay diagnostics (milliseconds
// since request start); pointer fields distinguish a genuine 0ms measurement
// from an older daemon or unreached phase.
type RelayTiming struct {
	ConnReused bool   `json:"conn_reused,omitempty"`
	ConnMs     *int64 `json:"conn_ms,omitempty"`
	WroteMs    *int64 `json:"wrote_ms,omitempty"`
	HeadMs     *int64 `json:"head_ms,omitempty"`
}

// RelayHead is the first non-empty chunk of a relayed response: the status and
// headers, or Err when no response came. Sent is set once a connection to
// the upstream was made, so the request may have reached it. Busy is the
// daemon refusing a request over its stream limit.
type RelayHead struct {
	Status int         `json:"status,omitempty"`
	Header http.Header `json:"header,omitempty"`
	Err    string      `json:"err,omitempty"`
	Sent   bool        `json:"sent,omitempty"`
	Busy   bool        `json:"busy,omitempty"`
	RelayTiming
}

// ErrRelay is every relayed exchange's failure; errors.As a *RelayError
// says where it failed.
var ErrRelay = errors.New("machine: relay failed")

// RelayError is a relayed exchange that failed after its call was made.
// Sent: the request may have reached the upstream. Path: the machine or
// its connection failed, not the upstream: the daemon was lost or over
// its limit, or the caller's lease went. Busy is the daemon's stream
// limit; CallerLost the caller's lease taken over; InGrace marks a queued
// call canceled while the machine is still inside its reconnect grace window.
type RelayError struct {
	Sent, Path, Busy, CallerLost, InGrace bool
	Detail                                string
	RelayTiming
}

func (e *RelayError) Error() string {
	if e.Detail == "" {
		return ErrRelay.Error()
	}
	return ErrRelay.Error() + ": " + e.Detail
}

func (e *RelayError) Unwrap() error { return ErrRelay }

// RelayFailure is how a relay call that ended with o failed; head is
// whether its head had arrived. It is nil for Completed.
func RelayFailure(o Outcome, head bool) *RelayError {
	switch o.Kind {
	case OutcomeCompleted:
		return nil
	case OutcomeLost:
		return &RelayError{Sent: true, Path: true, Detail: "the machine was lost"}
	case OutcomeTimedOut:
		return &RelayError{Sent: true, Detail: "timed out"}
	case OutcomeCancelled:
		if o.Cancel == CancelCallerLost {
			return &RelayError{Sent: true, Path: true, CallerLost: true, Detail: "the caller's lease was lost"}
		}
		return &RelayError{Sent: true, Detail: "cancelled"}
	}
	switch o.Failure {
	case FailureOffline, FailureRevoked:
		return &RelayError{Path: true, Detail: "the machine went offline"}
	case FailureTruncated:
		return &RelayError{Sent: true, Detail: "the response passed the body limit"}
	}
	return &RelayError{Sent: head, Detail: o.Detail}
}
