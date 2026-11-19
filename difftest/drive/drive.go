// Package drive runs a scenario's steps against a system. It owns the fake
// upstream, the streams, the captured variables and the transcript; a
// System only starts, signals and addresses its server processes, so both
// systems are driven by the same code.
package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/difftest/scenario"
)

// ErrUnsupported ends a run at a step the system cannot take; the system
// wraps it with the reason.
var ErrUnsupported = errors.New("unsupported step")

// StepError is a run that ended at step Index of Scenario.
type StepError struct {
	Scenario string
	Index    int
	Step     scenario.Step
	Err      error
}

func (e *StepError) Error() string {
	return fmt.Sprintf("%s step %d (%T): %v", e.Scenario, e.Index, e.Step, e.Err)
}

func (e *StepError) Unwrap() error { return e.Err }

// ServerOpts is what a system needs to start one server process.
type ServerOpts struct {
	Dir      string // a fresh directory for this process
	Upstream string // the fake upstream's base URL
	Step     scenario.StartServer
	// SkillsDir holds Step.Skills, one directory each; "" when it names
	// none.
	SkillsDir string
}

// System is one backend run as processes.
type System interface {
	// Supports returns nil, or ErrUnsupported wrapped with the reason the
	// system cannot take st. It is asked before every step.
	Supports(st scenario.Step) error
	StartServer(ctx context.Context, opts ServerOpts) error
	Signal(proc string, sig syscall.Signal) error
	WaitExit(proc string, timeout time.Duration) (map[string]any, error)
	// BaseURL is proc's /api root.
	BaseURL(proc string) (string, error)
	// Auth adds what a request to proc must carry.
	Auth(proc string, req *http.Request)
	// Close stops everything the system started.
	Close()
}

// Computer is a system that can pair a user machine with a server.
type Computer interface {
	StartComputer(ctx context.Context, proc, dir string) (id, workDir string, err error)
	ComputerOffline() error
	ComputerOnline() error
	Fact(what, arg string) any
}

// Prober is a system whose database the harness may read.
type Prober interface {
	Probe(ctx context.Context, sql string) []map[string]any
}

// Run runs s against sys in env.WorkDir and returns the transcript with the
// work dir replaced by <rundir>. On a step error it returns what was
// recorded so far, with the error a *StepError.
func Run(ctx context.Context, sys System, s scenario.Scenario, env scenario.Env) (scenario.Transcript, error) {
	up, err := fakeup.Start(scenario.Model)
	if err != nil {
		return scenario.Transcript{}, err
	}
	defer up.Close()
	for lane, replies := range s.Upstream {
		up.Push(lane, replies...)
	}
	x := &executor{ctx: ctx, sys: sys, dir: env.WorkDir, up: up,
		streams: map[string]*stream{}, devices: map[string]*stream{}, vars: vars{"upstream": up.URL()},
		tr: scenario.Transcript{Scenario: s.Name, Probes: map[string][]map[string]any{}}}
	defer x.teardown()
	for i, st := range s.Steps {
		err := sys.Supports(st)
		if err == nil {
			err = x.do(i, st)
		}
		if err != nil {
			x.collect()
			return x.tr, &StepError{Scenario: s.Name, Index: i, Step: st, Err: err}
		}
	}
	x.collect()
	return scrub(x.tr, env.WorkDir)
}

// scrub replaces the run's own directory, which differs per run, with
// <rundir> everywhere in the transcript.
func scrub(tr scenario.Transcript, dir string) (scenario.Transcript, error) {
	raw, err := json.Marshal(tr)
	if err != nil {
		return tr, err
	}
	s := string(raw)
	real, _ := filepath.EvalSymlinks(dir)
	for _, d := range []string{real, dir} {
		if d != "" {
			s = strings.ReplaceAll(s, d, "<rundir>")
		}
	}
	var out scenario.Transcript
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	return out, d.Decode(&out)
}
