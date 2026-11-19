package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/egress/domain"
)

// fakeSender records the calls it got and answers with its fields.
type fakeSender struct {
	ready egress.Readiness
	resp  *egress.Response
	err   error
	sends []egress.Request
	reads int
}

func (f *fakeSender) Ready(context.Context, egress.Target) egress.Readiness {
	f.reads++
	return f.ready
}

func (f *fakeSender) Send(_ context.Context, _ egress.Target, r egress.Request) (*egress.Response, error) {
	f.sends = append(f.sends, r)
	return f.resp, f.err
}

func TestByLocationDispatch(t *testing.T) {
	server := &fakeSender{ready: domain.Ready(), resp: &egress.Response{Status: 200}}
	machine := &fakeSender{ready: domain.NotReady(domain.ReasonMachineOffline, "")}
	m := map[egress.Location]egress.Sender{
		egress.LocationServer:  server,
		egress.LocationMachine: machine,
	}
	s := ByLocation(m)
	delete(m, egress.LocationServer) // later edits to m must not reach s

	if got := s.Ready(t.Context(), egress.Target{Location: egress.LocationServer}); !got.OK {
		t.Fatalf("server Ready = %+v, want OK", got)
	}
	got := s.Ready(t.Context(), egress.Target{Location: egress.LocationMachine, Machine: "m1"})
	if got.OK || got.Reason != egress.ReasonMachineOffline {
		t.Fatalf("machine Ready = %+v, want machine_offline", got)
	}
	resp, err := s.Send(t.Context(), egress.Target{Location: egress.LocationServer}, egress.Request{ID: "r1"})
	if err != nil || resp.Status != 200 {
		t.Fatalf("Send = %v, %v", resp, err)
	}
	if len(server.sends) != 1 || server.sends[0].ID != "r1" || len(machine.sends) != 0 {
		t.Fatalf("server sends %v, machine sends %v", server.sends, machine.sends)
	}
}

func TestByLocationUnregistered(t *testing.T) {
	server := &fakeSender{ready: domain.Ready()}
	s := ByLocation(map[egress.Location]egress.Sender{egress.LocationServer: server})
	for _, loc := range []egress.Location{egress.LocationBrowser, "", "elsewhere"} {
		t.Run(string(loc), func(t *testing.T) {
			tg := egress.Target{Location: loc}
			if r := s.Ready(t.Context(), tg); r.OK || r.Reason != egress.ReasonLocationInvalid {
				t.Fatalf("Ready = %+v, want location_invalid", r)
			}
			resp, err := s.Send(t.Context(), tg, egress.Request{ID: "r"})
			if resp != nil {
				t.Fatalf("Send resp = %v, want nil", resp)
			}
			var e *egress.Error
			if !errors.As(err, &e) || e.Kind != egress.KindNotReady || e.Reason != egress.ReasonLocationInvalid {
				t.Fatalf("Send err = %v, want NotReady location_invalid", err)
			}
			if !egress.NotSent(err) || !errors.Is(err, domain.ErrLocationInvalid) {
				t.Fatalf("Send err = %v, want NotSent and ErrLocationInvalid", err)
			}
		})
	}
	if server.reads != 0 || len(server.sends) != 0 {
		t.Fatalf("server was used for another location: reads=%d sends=%d", server.reads, len(server.sends))
	}
}
