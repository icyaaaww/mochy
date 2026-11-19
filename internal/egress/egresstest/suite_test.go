package egresstest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// refSender is a minimal direct sender used only to prove the suite: a
// provider that keeps every promise must pass it.
type refSender struct {
	policy domain.NetPolicy
	client *http.Client
}

func newRefSender(p domain.NetPolicy) *refSender {
	d := &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		return domain.CheckDialAddr(p, ap.Addr())
	}}
	tr := &http.Transport{Proxy: nil, DialContext: d.DialContext}
	return &refSender{policy: p, client: &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (s *refSender) Ready(context.Context, egress.Target) egress.Readiness {
	return domain.DirectReadiness()
}

func (s *refSender) Send(ctx context.Context, _ egress.Target, r egress.Request) (*egress.Response, error) {
	if err := domain.ValidateRequest(r); err != nil {
		return nil, err
	}
	var phase atomic.Int64
	reach := func(p domain.SendPhase) { phase.Store(max(phase.Load(), int64(p))) }
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { reach(domain.PhaseResolving) },
		ConnectStart:         func(string, string) { reach(domain.PhaseConnecting) },
		GotConn:              func(httptrace.GotConnInfo) { reach(domain.PhaseConnAcquired) },
		WroteRequest:         func(httptrace.WroteRequestInfo) { reach(domain.PhaseRequestWritten) },
		GotFirstResponseByte: func() { reach(domain.PhaseHeadReceived) },
	})
	hr, err := http.NewRequestWithContext(ctx, r.Method, r.URL, bytes.NewReader(r.Body))
	if err != nil {
		return nil, domain.Refuse(domain.ReasonInvalidRequest, err.Error())
	}
	hr.Header = r.Header.Clone()
	if hr.Header == nil {
		hr.Header = http.Header{}
	}
	r.Auth.Apply(hr.Header)
	resp, err := s.client.Do(hr)
	if err != nil {
		return nil, s.classify(domain.SendPhase(phase.Load()), err)
	}
	return &egress.Response{Status: resp.StatusCode, Header: resp.Header, Body: func(yield func([]byte, error) bool) {
		defer resp.Body.Close()
		buf := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 && !yield(bytes.Clone(buf[:n]), nil) {
				return
			}
			if err != nil {
				if err != io.EOF {
					yield(nil, s.classify(domain.PhaseStreaming, bodyErr(ctx, err)))
				}
				return
			}
		}
	}}, nil
}

func bodyErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (s *refSender) classify(reached domain.SendPhase, err error) error {
	var e *domain.Error
	if errors.As(err, &e) {
		return e
	}
	return domain.ClassifyDirectFailure(reached, "").AsError(err)
}

func TestSuiteAgainstReferenceSender(t *testing.T) {
	Run(t, Provider{
		Caps:          Caps{PreciseFailure: true, RawRedirect: true, PrivateBlock: true},
		NotApplicable: contract.NotApplicable{"ForbiddenHeaders": "the reference sender sends every header, as the server does"},
		New: func(*testing.T) (egress.Sender, egress.Target) {
			return newRefSender(domain.NetPolicy{}), egress.Target{Location: egress.LocationServer}
		},
		NotReady: func(*testing.T) []NotReadyCase {
			return []NotReadyCase{
				{"MachineOffline", machineSender{domain.MachineStatus{HasHttpRelay: true}}, egress.Target{Location: egress.LocationMachine, Machine: "m"}, egress.ReasonMachineOffline},
				{"MachineRevoked", machineSender{domain.MachineStatus{Revoked: true}}, egress.Target{Location: egress.LocationMachine, Machine: "m"}, egress.ReasonMachineRevoked},
			}
		},
		Blocking: func(*testing.T) (egress.Sender, egress.Target) {
			return newRefSender(domain.NetPolicy{BlockPrivateNetworks: true}), egress.Target{Location: egress.LocationServer}
		},
	})
}

// machineSender is a machine-like provider that never gets past readiness.
type machineSender struct{ status domain.MachineStatus }

func (m machineSender) Ready(context.Context, egress.Target) egress.Readiness {
	return domain.MachineReadiness(m.status)
}

func (m machineSender) Send(ctx context.Context, t egress.Target, _ egress.Request) (*egress.Response, error) {
	if err := m.Ready(ctx, t).Err(); err != nil {
		return nil, err
	}
	return nil, domain.Refuse(domain.ReasonMachineNoRelay, "egresstest machine never sends")
}
