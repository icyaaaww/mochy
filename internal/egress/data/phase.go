package data

import (
	"net/http/httptrace"
	"sync/atomic"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// phaseTracker records the furthest SendPhase and writes per-stage transport
// timings directly into the attempt's egress.Observation. Trace hooks may run
// on the transport's dialing or writing goroutines, so phase advances
// atomically and Observation guards its own fields.
type phaseTracker struct {
	clk kernel.Clock
	v   atomic.Int64
	obs *egress.Observation
}

func newPhaseTracker(clk kernel.Clock, obs *egress.Observation) *phaseTracker {
	obs.RecordStart(clk.Now())
	return &phaseTracker{clk: clk, obs: obs}
}

func (p *phaseTracker) reach(ph domain.SendPhase) {
	for {
		cur := p.v.Load()
		if int64(ph) <= cur || p.v.CompareAndSwap(cur, int64(ph)) {
			return
		}
	}
}

func (p *phaseTracker) load() domain.SendPhase { return domain.SendPhase(p.v.Load()) }

func (p *phaseTracker) gotConn(info httptrace.GotConnInfo) {
	p.reach(domain.PhaseConnAcquired)
	p.obs.RecordConn(p.clk.Now(), info.Reused)
}

func (p *phaseTracker) wroteRequest(info httptrace.WroteRequestInfo) {
	if info.Err != nil {
		return
	}
	p.reach(domain.PhaseRequestWritten)
	p.obs.RecordWrote(p.clk.Now())
}

func (p *phaseTracker) firstResponseByte() {
	p.reach(domain.PhaseHeadReceived)
	// An early response head (such as HTTP 413/400 before the body finishes
	// writing) ends the send stage via RecordHead without fabricating WroteAt.
	p.obs.RecordHead(p.clk.Now())
}

func (p *phaseTracker) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { p.reach(domain.PhaseResolving) },
		ConnectStart:         func(string, string) { p.reach(domain.PhaseConnecting) },
		GotConn:              p.gotConn,
		WroteRequest:         p.wroteRequest,
		GotFirstResponseByte: p.firstResponseByte,
	}
}
