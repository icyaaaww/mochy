package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// fakeTransport plays DirectTransport: it records the outgoing header with
// Auth written in as the last step, as the real transport does.
type fakeTransport struct {
	resp    *egress.Response
	reached domain.SendPhase
	err     error
	calls   int
	gotReq  domain.Request
	wire    http.Header // the header as it would leave the process
	gotPol  domain.NetPolicy
}

func (f *fakeTransport) Do(_ context.Context, r domain.Request, p domain.NetPolicy) (*egress.Response, domain.SendPhase, error) {
	f.calls++
	f.gotReq, f.gotPol = r, p
	f.wire = r.Header.Clone()
	if f.wire == nil {
		f.wire = http.Header{}
	}
	r.Auth.Apply(f.wire)
	return f.resp, f.reached, f.err
}

func chunks(parts []string, end error) func(func([]byte, error) bool) {
	return func(yield func([]byte, error) bool) {
		for _, p := range parts {
			if !yield([]byte(p), nil) {
				return
			}
		}
		if end != nil {
			yield(nil, end)
		}
	}
}

func okResp(parts ...string) *egress.Response {
	return &egress.Response{Status: 200, Header: http.Header{"X-Up": {"1"}}, Body: chunks(parts, nil)}
}

var server = egress.Target{Location: egress.LocationServer, Owner: "o1"}

func directReq() egress.Request {
	return egress.Request{ID: "req-1", Method: http.MethodPost, URL: "https://api.example.com/v1/chat",
		Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{}`)}
}

func TestDirectReadyAlwaysOK(t *testing.T) {
	d := NewDirectSender(&fakeTransport{}, domain.NetPolicy{})
	if r := d.Ready(t.Context(), server); !r.OK || r.Reason != egress.ReasonReady {
		t.Fatalf("Ready = %+v, want OK", r)
	}
}

func TestDirectSendPassesThrough(t *testing.T) {
	for _, status := range []int{200, 302, 429} {
		tr := &fakeTransport{resp: okResp("a", "b")}
		tr.resp.Status = status
		pol := domain.NetPolicy{BlockPrivateNetworks: true}
		resp, err := NewDirectSender(tr, pol).Send(t.Context(), server, directReq())
		if err != nil {
			t.Fatalf("status %d: Send err = %v", status, err)
		}
		got, err := collect(resp)
		if resp.Status != status || resp.Header.Get("X-Up") != "1" || got != "ab" || err != nil {
			t.Fatalf("status %d: got %d %q %v", status, resp.Status, got, err)
		}
		if tr.calls != 1 || tr.gotPol != pol || tr.gotReq.ID != "req-1" {
			t.Fatalf("transport calls=%d policy=%+v id=%q", tr.calls, tr.gotPol, tr.gotReq.ID)
		}
	}
}

func collect(resp *egress.Response) (string, error) {
	var b []byte
	for c, err := range resp.Body {
		if err != nil {
			return string(b), err
		}
		b = append(b, c...)
	}
	return string(b), nil
}

func TestDirectSendRefusedBeforeTransport(t *testing.T) {
	cases := []struct {
		name   string
		target egress.Target
		edit   func(*egress.Request)
		kind   egress.Kind
		reason egress.Reason
	}{
		{"browser target", egress.Target{Location: egress.LocationBrowser}, func(*egress.Request) {},
			egress.KindNotReady, egress.ReasonLocationInvalid},
		{"zero location", egress.Target{}, func(*egress.Request) {},
			egress.KindNotReady, egress.ReasonLocationInvalid},
		{"ftp url", server, func(r *egress.Request) { r.URL = "ftp://api.example.com/x" },
			egress.KindBlocked, egress.ReasonInvalidRequest},
		{"relative url", server, func(r *egress.Request) { r.URL = "/v1/chat" },
			egress.KindBlocked, egress.ReasonInvalidRequest},
		{"header carries auth header", server, func(r *egress.Request) {
			r.Auth = egress.Auth{Header: "Authorization", Prefix: "Bearer ", Value: kernel.NewSecret("sk")}
			r.Header.Set("authorization", "Bearer other")
		}, egress.KindBlocked, egress.ReasonForbiddenHeader},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := &fakeTransport{resp: okResp()}
			r := directReq()
			c.edit(&r)
			resp, err := NewDirectSender(tr, domain.NetPolicy{}).Send(t.Context(), c.target, r)
			if resp != nil || tr.calls != 0 {
				t.Fatalf("resp=%v transport calls=%d, want refused before transport", resp, tr.calls)
			}
			wantErr(t, err, c.kind, false, c.reason)
		})
	}
}

func TestDirectSendTransportFailure(t *testing.T) {
	raw := errors.New("dial: connection refused")
	blocked := domain.Refuse(domain.ReasonPrivateNetwork, "10.0.0.1")
	cases := []struct {
		reached domain.SendPhase
		err     error
		kind    egress.Kind
		sent    bool
		reason  egress.Reason
	}{
		{domain.PhaseNotStarted, context.Canceled, egress.KindUnreachable, false, ""},
		{domain.PhaseResolving, raw, egress.KindUnreachable, false, ""},
		{domain.PhaseConnecting, raw, egress.KindUnreachable, false, ""},
		{domain.PhaseConnecting, &wrapped{blocked}, egress.KindBlocked, false, egress.ReasonPrivateNetwork},
		{domain.PhaseConnAcquired, io.ErrUnexpectedEOF, egress.KindInterrupted, true, ""},
		{domain.PhaseRequestWritten, raw, egress.KindInterrupted, true, ""},
		{domain.PhaseHeadReceived, raw, egress.KindInterrupted, true, ""},
	}
	for _, c := range cases {
		tr := &fakeTransport{reached: c.reached, err: c.err}
		resp, err := NewDirectSender(tr, domain.NetPolicy{}).Send(t.Context(), server, directReq())
		if resp != nil {
			t.Fatalf("phase %d: resp = %v, want nil", c.reached, resp)
		}
		wantErr(t, err, c.kind, c.sent, c.reason)
		if !errors.Is(err, c.err) && !errors.Is(err, domain.ErrPrivateNetworkBlocked) {
			t.Fatalf("phase %d: err %v lost its cause %v", c.reached, err, c.err)
		}
	}
}

// wrapped stands for the net.OpError a dialer Control refusal arrives in.
type wrapped struct{ err error }

func (w *wrapped) Error() string { return "dial tcp: " + w.err.Error() }
func (w *wrapped) Unwrap() error { return w.err }

func wantErr(t *testing.T, err error, kind egress.Kind, maybeSent bool, reason egress.Reason) {
	t.Helper()
	var e *egress.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v (%T), want *egress.Error", err, err)
	}
	if e.Kind != kind || e.MaybeSent != maybeSent || e.Reason != reason {
		t.Fatalf("err = %+v, want kind=%s maybeSent=%v reason=%q", e, kind, maybeSent, reason)
	}
}

func TestDirectSendBodyError(t *testing.T) {
	for _, cause := range []error{io.ErrUnexpectedEOF, context.Canceled} {
		tr := &fakeTransport{resp: &egress.Response{Status: 200, Body: chunks([]string{"part"}, cause)}}
		resp, err := NewDirectSender(tr, domain.NetPolicy{}).Send(t.Context(), server, directReq())
		if err != nil {
			t.Fatalf("Send: %v", err)
		}
		got, err := collect(resp)
		if got != "part" {
			t.Fatalf("body = %q, want the prefix before the error", got)
		}
		wantErr(t, err, egress.KindInterrupted, true, "")
		if !errors.Is(err, cause) {
			t.Fatalf("body err %v lost its cause %v", err, cause)
		}
	}
}

func TestDirectSendBodyBreakStopsSource(t *testing.T) {
	var pulled []string
	src := func(yield func([]byte, error) bool) {
		for _, p := range []string{"a", "b", "c"} {
			pulled = append(pulled, p)
			if !yield([]byte(p), nil) {
				return
			}
		}
	}
	tr := &fakeTransport{resp: &egress.Response{Status: 200, Body: src}}
	resp, err := NewDirectSender(tr, domain.NetPolicy{}).Send(t.Context(), server, directReq())
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	for range resp.Body {
		break
	}
	if !slices.Equal(pulled, []string{"a"}) {
		t.Fatalf("source pulled %v after break, want only the first chunk", pulled)
	}
}

func TestDirectSendNilBody(t *testing.T) {
	tr := &fakeTransport{resp: &egress.Response{Status: 204}}
	resp, err := NewDirectSender(tr, domain.NetPolicy{}).Send(t.Context(), server, directReq())
	if err != nil || resp.Status != 204 || resp.Body != nil {
		t.Fatalf("Send = %+v, %v; want 204 with nil body", resp, err)
	}
}

func TestDirectSendRequestBlockPrivateNetworksOverridesOpenPolicy(t *testing.T) {
	tr := &fakeTransport{resp: okResp("ok")}
	req := directReq()
	req.BlockPrivateNetworks = true
	if _, err := NewDirectSender(tr, domain.NetPolicy{BlockPrivateNetworks: false}).Send(t.Context(), server, req); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !tr.gotPol.BlockPrivateNetworks {
		t.Fatalf("policy = %+v, want BlockPrivateNetworks=true", tr.gotPol)
	}
}
