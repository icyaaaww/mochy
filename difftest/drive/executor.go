package drive

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/difftest/scenario"
)

// executor runs one scenario's steps.
type executor struct {
	ctx      context.Context
	sys      System
	dir      string
	up       *fakeup.Server
	computer Computer // set once StartComputer ran
	streams  map[string]*stream
	devices  map[string]*stream // activity feeds followed, apart from the transcript
	vars     vars
	tr       scenario.Transcript
}

// collect copies the streams and the upstream log into the transcript.
func (x *executor) collect() {
	x.tr.Streams = map[string][]scenario.SSEFrame{}
	for name, s := range x.streams {
		x.tr.Streams[name] = s.snapshot()
	}
	x.tr.Upstream = map[string][]fakeup.Request{}
	x.tr.SideCalls = nil
	for _, req := range x.up.Requests() {
		if req.Lane == "" {
			x.tr.SideCalls = append(x.tr.SideCalls, req)
			continue
		}
		x.tr.Upstream[req.Lane] = append(x.tr.Upstream[req.Lane], req)
	}
}

// teardown cancels the streams, then lets the system stop what it started
// (the old one stops its computer as Ctrl-C would, then kills the servers).
func (x *executor) teardown() {
	for _, s := range x.streams {
		s.cancel()
	}
	for _, s := range x.devices {
		s.cancel()
	}
	x.sys.Close()
}

func (x *executor) record(i int, label string, result any) {
	x.tr.Steps = append(x.tr.Steps, scenario.StepFrame{Step: fmt.Sprintf("%02d %s", i, label), Result: result})
}

func (x *executor) stream(name string) (*stream, error) {
	s, ok := x.streams[name]
	if !ok {
		return nil, fmt.Errorf("no stream %q", name)
	}
	return s, nil
}

func (x *executor) procDir(name string) string {
	d := filepath.Join(x.dir, name)
	_ = os.MkdirAll(d, 0o755)
	return d
}

// writeSkills writes skills as one directory per skill under the run's
// skills dir, shared by its servers, and returns that dir; "" for none.
func (x *executor) writeSkills(skills []scenario.Skill) (string, error) {
	if len(skills) == 0 {
		return "", nil
	}
	root := filepath.Join(x.dir, "skills")
	for _, s := range skills {
		dir := filepath.Join(root, s.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		md := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n%s\n", s.Name, s.Description, s.Body)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o644); err != nil {
			return "", err
		}
	}
	return root, nil
}

func (x *executor) startComputer(i int, st scenario.StartComputer) error {
	c, ok := x.sys.(Computer)
	if !ok {
		return fmt.Errorf("%w: the system has no computer", ErrUnsupported)
	}
	id, workDir, err := c.StartComputer(x.ctx, st.Proc, x.procDir("computer"))
	if err != nil {
		return err
	}
	x.computer = c
	x.vars["machine"] = id
	x.vars["workdir"] = workDir
	x.up.Set("machine", id)
	x.up.Set("workdir", workDir)
	return x.poll(i, scenario.Poll{Name: "computer online", Proc: st.Proc, Path: "/v1/machines",
		Field: "machines[id={{machine}}].online", Want: true, Timeout: 20 * time.Second})
}

func (x *executor) check(i int, st scenario.Check) {
	if x.computer == nil {
		x.record(i, "check "+st.Name, "no computer")
		return
	}
	deadline := time.Now().Add(st.Timeout)
	v := x.computer.Fact(st.What, x.vars.expand(st.Arg))
	for v != st.Want && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		v = x.computer.Fact(st.What, x.vars.expand(st.Arg))
	}
	x.record(i, "check "+st.Name, v)
}

func timeoutOr(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
