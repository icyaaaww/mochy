package data

import (
	"net/http/httptrace"
	"sync/atomic"

	"github.com/mochyai/mochy/internal/egress/domain"
)

// phaseTracker records the furthest SendPhase. Trace hooks may run on the
// transport's dialing goroutines, so it is atomic and only moves forward.
type phaseTracker struct{ v atomic.Int64 }

func (p *phaseTracker) reach(ph domain.SendPhase) {
	for {
		cur := p.v.Load()
		if int64(ph) <= cur || p.v.CompareAndSwap(cur, int64(ph)) {
			return
		}
	}
}

func (p *phaseTracker) load() domain.SendPhase { return domain.SendPhase(p.v.Load()) }

func (p *phaseTracker) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { p.reach(domain.PhaseResolving) },
		ConnectStart:         func(string, string) { p.reach(domain.PhaseConnecting) },
		GotConn:              func(httptrace.GotConnInfo) { p.reach(domain.PhaseConnAcquired) },
		WroteRequest:         func(httptrace.WroteRequestInfo) { p.reach(domain.PhaseRequestWritten) },
		GotFirstResponseByte: func() { p.reach(domain.PhaseHeadReceived) },
	}
}
