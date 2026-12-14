package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

var allCaps = Capabilities{Exec: true, FS: true, Process: true, HTTPRelay: true}

func capableMachine() *Machine {
	m := NewLocalMachine("alice", "i", Metadata{})
	m.caps = allCaps
	m.proto = ProtoGet
	return m
}

var relayCaller = kernel.LeaseRef{Key: "egress/req1", Gen: 1}

func connectedView(m *Machine, epoch Epoch) HolderView {
	return HolderView{Machine: m.ID(), State: StateConnected, Epoch: epoch}
}

func TestNewCallValidates(t *testing.T) {
	m := capableMachine()
	putProto := capableMachine()
	putProto.proto = ProtoPut
	walkProto := capableMachine()
	walkProto.proto = ProtoWalk
	oldProto := capableMachine()
	oldProto.proto = ProtocolVersion{Major: 1, Minor: 0}
	bare := NewLocalMachine("alice", "j", Metadata{})
	local := Route{Kind: RouteLocal, Epoch: 1}
	dl := t0.Add(time.Minute)
	tests := []struct {
		name   string
		m      *Machine
		op     OpKind
		caller kernel.LeaseRef
		route  Route
		want   error
	}{
		{"exec", m, "exec.run", kernel.LeaseRef{}, local, nil},
		{"walk on 1.1", walkProto, OpFSWalk, kernel.LeaseRef{}, local, nil},
		{"walk on 1.2", putProto, OpFSWalk, kernel.LeaseRef{}, local, nil},
		{"walk on 1.3", m, OpFSWalk, kernel.LeaseRef{}, local, nil},
		{"walk rejected on 1.0", oldProto, OpFSWalk, kernel.LeaseRef{}, local, ErrCapabilityMissing},
		{"put on 1.2", putProto, OpFSPut, kernel.LeaseRef{}, local, nil},
		{"put on 1.3", m, OpFSPut, kernel.LeaseRef{}, local, nil},
		{"put rejected on 1.1", walkProto, OpFSPut, kernel.LeaseRef{}, local, ErrCapabilityMissing},
		{"put rejected on 1.0", oldProto, OpFSPut, kernel.LeaseRef{}, local, ErrCapabilityMissing},
		{"get on 1.3", m, OpFSGet, kernel.LeaseRef{}, local, nil},
		{"get rejected on 1.2", putProto, OpFSGet, kernel.LeaseRef{}, local, ErrCapabilityMissing},
		{"get rejected on 1.1", walkProto, OpFSGet, kernel.LeaseRef{}, local, ErrCapabilityMissing},
		{"get rejected on 1.0", oldProto, OpFSGet, kernel.LeaseRef{}, local, ErrCapabilityMissing},
		{"relay with caller", m, "httprelay.request", relayCaller, local, nil},
		{"relay without caller (a probe)", m, "httprelay.request", kernel.LeaseRef{}, local, nil},
		{"relay with a half caller", m, "httprelay.request", kernel.LeaseRef{Key: "egress/req1"}, local, ErrCallerInvalid},
		{"exec with caller", m, "exec.run", relayCaller, local, nil},
		{"missing capability", bare, "exec.run", kernel.LeaseRef{}, local, ErrCapabilityMissing},
		{"world needs no capability", bare, OpWorldEnsure, kernel.LeaseRef{}, local, nil},
		{"unknown kind", m, "teleport.now", kernel.LeaseRef{}, local, ErrInvalid},
		{"no route", m, "exec.run", kernel.LeaseRef{}, Route{}, ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := NewCall("c1", tt.m, tt.route, Op{Kind: tt.op}, tt.caller, nil, dl)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func dispatchedCall(t *testing.T, op OpKind, route RouteKind) (*Call, *Machine) {
	t.Helper()
	m := capableMachine()
	caller := kernel.LeaseRef{}
	if op == "httprelay.request" {
		caller = relayCaller
	}
	c, _, err := NewCall("c1", m, Route{Kind: route, Epoch: 5}, Op{Kind: op}, caller, SealedHeaders("h"), t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	sent, h, ev, err := c.Dispatch(connectedView(m, 5), t0)
	if err != nil || string(h) != "h" || ev.Epoch != 5 || sent.Kind != op {
		t.Fatalf("dispatch %+v %q %+v %v", sent, h, ev, err)
	}
	if _, _, _, err := c.Dispatch(connectedView(m, 5), t0); !errors.Is(err, ErrCallClosed) {
		t.Fatalf("second dispatch: %v", err)
	}
	return c, m
}

func TestReportEpochAndMachine(t *testing.T) {
	tests := []struct {
		name  string
		from  kernel.MachineID
		epoch Epoch
		out   Outcome
		want  error
	}{
		{"same epoch", "", 5, Completed(), nil},
		{"newer epoch after reconnect", "", 6, Completed(), nil},
		{"stale epoch", "", 4, Completed(), ErrStaleEpoch},
		{"other machine", "intruder", 5, Completed(), ErrWrongMachine},
		{"daemon cannot report lost", "", 5, Lost(), ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, m := dispatchedCall(t, "exec.run", RouteRemote)
			from := tt.from
			if from == "" {
				from = m.ID()
			}
			if _, err := c.Report(from, tt.epoch, tt.out, t0); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestSettle(t *testing.T) {
	m := capableMachine()
	off := HolderView{Machine: m.ID(), State: StateOffline}
	rev := HolderView{Machine: m.ID(), State: StateRevoked}
	queued := func() *Call {
		c, _, _ := NewCall("c1", m, Route{Kind: RouteRemote}, Op{Kind: "exec.run"}, kernel.LeaseRef{}, nil, t0.Add(time.Minute))
		return c
	}
	dispatched := func() *Call { c, _ := dispatchedCall(t, "exec.run", RouteRemote); return c }
	tests := []struct {
		name string
		c    *Call
		hv   HolderView
		now  time.Time
		want Outcome
		ok   bool
	}{
		{"queued offline fails", queued(), off, t0, Failed(FailureOffline), true},
		{"dispatched offline lost", dispatched(), off, t0, Lost(), true},
		{"dispatched revoked lost", dispatched(), rev, t0, Lost(), true},
		{"queued revoked fails", queued(), rev, t0, Failed(FailureRevoked), true},
		{"deadline", queued(), connectedView(m, 5), t0.Add(time.Minute), TimedOut(), true},
		{"connected stays", dispatched(), connectedView(m, 6), t0, Outcome{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev, ok := tt.c.Settle(tt.hv, tt.now)
			if ok != tt.ok || ev.Outcome != tt.want {
				t.Fatalf("settle %+v %v", ev, ok)
			}
		})
	}
}

func TestCancel(t *testing.T) {
	m := capableMachine()
	q, _, _ := NewCall("c1", m, Route{Kind: RouteRemote}, Op{Kind: "exec.run"}, kernel.LeaseRef{}, nil, t0.Add(time.Minute))
	if _, send := q.Cancel(t0); send || !q.Ended() || q.Outcome() != Cancelled(CancelRequested) {
		t.Fatalf("queued cancel: send=%v state=%v", send, q.State())
	}
	d, _ := dispatchedCall(t, "exec.run", RouteRemote)
	ev, send := d.Cancel(t0)
	if !send || ev.Epoch != 5 || d.State() != CallCancelRequestedState {
		t.Fatalf("dispatched cancel %+v %v", ev, send)
	}
	if _, err := d.Report(m.ID(), 5, Cancelled(CancelRequested), t0); err != nil {
		t.Fatal(err)
	}
	if _, send := d.Cancel(t0); send {
		t.Fatal("cancel after end asked to send")
	}
	if _, ok := d.AbortCallerLost(t0); ok {
		t.Fatal("abort after end")
	}
}

// Dispatch hands the sender the whole op, payload included, exactly once.
// Afterwards a call no one requeues keeps no payload, and a durable one
// keeps it so it can be sent again.
func TestDispatchHandsOverPayload(t *testing.T) {
	m := capableMachine()
	hv := connectedView(m, 5)
	payload := []byte(`{"path":"a.txt"}`)

	c, _, err := NewCall("c-non-durable", m, Route{Kind: RouteLocal, Epoch: 5},
		Op{Kind: "fs.write", Payload: payload}, kernel.LeaseRef{}, SealedHeaders("h"), t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	sent, _, _, err := c.Dispatch(hv, t0)
	if err != nil {
		t.Fatal(err)
	}
	if sent.Kind != "fs.write" || string(sent.Payload) != string(payload) {
		t.Fatalf("non-durable dispatch handed over %+v, want the whole op", sent)
	}
	if c.Op().Payload != nil || c.Op().Kind != "fs.write" {
		t.Fatalf("non-durable after dispatch: op=%+v, want Kind=fs.write Payload=nil", c.Op())
	}
	if _, _, _, err := c.Dispatch(hv, t0); !errors.Is(err, ErrCallClosed) {
		t.Fatalf("second dispatch: %v, want ErrCallClosed", err)
	}

	d, _, err := NewDeferredCall("c-durable", m, Op{Kind: "process.release", Payload: payload}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Durable() {
		t.Fatal("deferred call is not durable")
	}
	sent, _, _, err = d.Dispatch(hv, t0)
	if err != nil {
		t.Fatal(err)
	}
	if sent.Kind != "process.release" || string(sent.Payload) != string(payload) {
		t.Fatalf("durable dispatch handed over %+v, want the whole op", sent)
	}
	if string(d.Op().Payload) != string(payload) || d.Op().Kind != "process.release" {
		t.Fatalf("durable after dispatch: op=%+v, want payload preserved", d.Op())
	}
}
