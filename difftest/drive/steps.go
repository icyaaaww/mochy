package drive

import (
	"fmt"
	"net/http"
	"syscall"
	"time"

	"github.com/mochyai/difftest/scenario"
)

func (x *executor) do(i int, st scenario.Step) error {
	switch st := st.(type) {
	case scenario.StartServer:
		skills, err := x.writeSkills(st.Skills)
		if err != nil {
			return err
		}
		return x.sys.StartServer(x.ctx, ServerOpts{Dir: x.procDir(st.Proc), Upstream: x.up.URL(), Step: st, SkillsDir: skills})
	case scenario.Signal:
		sig := syscall.SIGTERM
		if st.Kill {
			sig = syscall.SIGKILL
		}
		return x.sys.Signal(st.Proc, sig)
	case scenario.WaitExit:
		res, err := x.sys.WaitExit(st.Proc, timeoutOr(st.Timeout, time.Minute))
		if err != nil {
			return err
		}
		x.record(i, "exit "+st.Proc, res)
	case scenario.StartComputer:
		return x.startComputer(i, st)
	case scenario.ComputerOffline:
		if x.computer == nil {
			return fmt.Errorf("no computer")
		}
		return x.computer.ComputerOffline()
	case scenario.ComputerOnline:
		if x.computer == nil {
			return fmt.Errorf("no computer")
		}
		return x.computer.ComputerOnline()
	case scenario.HTTP:
		return x.http(st)
	case scenario.OpenSSE:
		return x.openSSE(st)
	case scenario.WaitFor:
		return x.waitFor(i, st)
	case scenario.WaitStreamEnd:
		return x.waitStreamEnd(i, st)
	case scenario.CloseStream:
		s, err := x.stream(st.Stream)
		if err != nil {
			return err
		}
		s.close(st.Through)
	case scenario.WaitGate:
		ch, err := x.up.Reached(st.Gate)
		if err != nil {
			return err
		}
		select {
		case <-ch:
			x.record(i, "gate "+st.Gate, "reached")
		case <-time.After(timeoutOr(st.Timeout, time.Minute)):
			x.record(i, "gate "+st.Gate, "not reached")
		}
	case scenario.ReleaseGate:
		return x.up.Release(st.Gate)
	case scenario.Sleep:
		time.Sleep(st.For)
	case scenario.Poll:
		return x.poll(i, st)
	case scenario.Follow:
		return x.follow(i, st)
	case scenario.Check:
		x.check(i, st)
	case scenario.WaitUpstream:
		deadline := time.Now().Add(timeoutOr(st.Timeout, time.Minute))
		for x.up.Calls(st.Lane) < st.N && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		x.record(i, "upstream "+st.Lane, map[string]any{"calls": x.up.Calls(st.Lane)})
	case scenario.Probe:
		// Probes are kept for the record only; a system without one skips them.
		if p, ok := x.sys.(Prober); ok {
			x.tr.Probes[st.Name] = p.Probe(x.ctx, x.vars.expand(st.SQL))
		}
	default:
		return fmt.Errorf("unknown step %T", st)
	}
	return nil
}

// feeds are the streams that push state snapshots, not a run's events.
var feeds = map[string]bool{"/v1/sessions/activity/events": true, "/v1/preferences/events": true}

func (x *executor) openSSE(st scenario.OpenSSE) error {
	base, err := x.sys.BaseURL(st.Proc)
	if err != nil {
		return err
	}
	method := http.MethodGet
	if st.Body != nil {
		method = http.MethodPost
	}
	path := x.vars.expand(st.Path)
	if x.tr.Opens == nil {
		x.tr.Opens = map[string]string{}
	}
	// The list feeds end in /events but carry no offsets and never resume.
	if !feeds[st.Path] {
		x.tr.Opens[st.Stream] = path
	}
	x.streams[st.Stream] = openStream(method, base+path, x.vars.expandAny(st.Body), func(r *http.Request) { x.sys.Auth(st.Proc, r) })
	return nil
}

func (x *executor) waitStreamEnd(i int, st scenario.WaitStreamEnd) error {
	s, err := x.stream(st.Stream)
	if err != nil {
		return err
	}
	end := s.await(timeoutOr(st.Timeout, time.Minute), func(_ []scenario.SSEFrame, ended bool) any {
		if ended {
			return s.end
		}
		return nil
	})
	if end == nil {
		end = map[string]any{"ended": false}
	}
	x.record(i, "end "+st.Stream, end)
	return nil
}

func (x *executor) waitFor(i int, st scenario.WaitFor) error {
	s, err := x.stream(st.Stream)
	if err != nil {
		return err
	}
	offset := ""
	got := s.await(timeoutOr(st.Timeout, time.Minute), func(frames []scenario.SSEFrame, ended bool) any {
		seen := 0
		for _, f := range frames {
			if f.Offset != "" {
				offset = f.Offset
			}
			if eventType(f) == st.Type && (st.Name == "" || eventName(f) == st.Name) {
				if seen++; seen >= max(st.N, 1) {
					return f
				}
			}
		}
		if ended {
			return "stream ended"
		}
		return nil
	})
	label := "wait " + st.Stream + " " + st.Type
	if st.Name != "" {
		label += " " + st.Name
	}
	if f, ok := got.(scenario.SSEFrame); ok {
		x.vars.save(f.Event, st.Save)
		if st.SaveOffset != "" {
			x.vars[st.SaveOffset] = offset
		}
		x.record(i, label, "seen")
		return nil
	}
	if got == nil {
		got = "timeout"
	}
	x.record(i, label, got)
	return nil
}
