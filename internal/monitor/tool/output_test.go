package tool_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// outputWorld is every monitor's target: its process output is data, of
// which the bytes before base were rotated away. openErr fails the open,
// readErr every read; maxes are the bounds the reads asked for.
type outputWorld struct {
	execenv.World
	data    []byte
	base    int64
	openErr error
	readErr error
	maxes   []int
}

func (w *outputWorld) OpenTarget(context.Context, kernel.BranchID, envapp.CallTarget) (execenv.World, error) {
	if w.openErr != nil {
		return nil, w.openErr
	}
	return w, nil
}

func (w *outputWorld) Process() execenv.Process { return outputProcess{w: w} }

// outputProcess reads its world's output.
type outputProcess struct {
	execenv.Process
	w *outputWorld
}

// Read returns what is kept from off, bounded by limit. A read at the end
// of the output would wait; no test makes one.
func (p outputProcess) Read(_ context.Context, _ execenv.StartKey, off int64, limit int) (execenv.Chunk, error) {
	w := p.w
	w.maxes = append(w.maxes, limit)
	if w.readErr != nil {
		return execenv.Chunk{}, w.readErr
	}
	off = max(off, w.base)
	end := min(off+int64(limit), w.base+int64(len(w.data)))
	if off >= end {
		panic("a read at the end of the output")
	}
	return execenv.Chunk{Data: w.data[off-w.base : end-w.base], Next: end}, nil
}

// stream creates a stream monitor in owner o's tree tr on branch b, and is
// its task_id.
func (f *fx) stream(o kernel.OwnerID, tr kernel.TreeID, b kernel.BranchID) string {
	f.t.Helper()
	sc := f.scope(o, tr, b)
	sc.World = pinned
	var r struct {
		TaskID string `json:"task_id"`
	}
	got := ok(f.t, f.exec(sc, toolsdomain.ToolMonitor, `{"description":"build","prompt":"look","command":"tail -f build.log"}`))
	if err := json.Unmarshal([]byte(got), &r); err != nil {
		f.t.Fatal(err)
	}
	return r.TaskID
}

// readArgs are MonitorOutput's arguments for id from from, with max_bytes
// when max is not 0.
func readArgs(id string, from int64, max int) string {
	args := `{"task_id":"` + id + `","from":` + strconv.FormatInt(from, 10)
	if max != 0 {
		args += `,"max_bytes":` + strconv.Itoa(max)
	}
	return args + "}"
}

// MonitorOutput reads a stream's output from any tree of its owner: the
// text and offsets the world returns, a read bounded by default and at
// most 64 KiB, the bytes rotated away before from counted, and no output
// yet for a stream that has not started. An ended stream's output can be
// read until it is released.
func TestMonitorOutputReadsTheStream(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.open("o1", "t1", "b1")
		f.open("o1", "t2", "b2")
		id := f.stream("o1", "t1", "b1")
		other := f.scope("o1", "t2", "b2")
		read := func(from int64, max int) string {
			t.Helper()
			return ok(t, f.exec(other, toolsdomain.ToolMonitorOutput, readArgs(id, from, max)))
		}

		f.world.readErr = execenv.ErrNotFound
		if got, want := read(7, 0), `{"from":7,"to":7,"text":""}`; got != want {
			t.Fatalf("a stream not started yet = %s, want %s", got, want)
		}

		f.world.readErr, f.world.data = nil, []byte("build 1 ok\nbuild 2 ok\n")
		if got, want := read(0, 0), `{"from":0,"to":22,"text":"build 1 ok\nbuild 2 ok\n"}`; got != want {
			t.Fatalf("a read = %s, want %s", got, want)
		}
		if got, want := read(11, 4), `{"from":11,"to":15,"text":"buil"}`; got != want {
			t.Fatalf("a bounded read = %s, want %s", got, want)
		}
		read(0, 1<<20)
		if got, want := fmt.Sprint(f.world.maxes), fmt.Sprint([]int{domain.DefaultOutputRead, domain.DefaultOutputRead, 4, domain.MaxOutputRead}); got != want {
			t.Fatalf("reads asked for %s, want %s: the default, as given, then the cap", got, want)
		}

		f.world.data, f.world.base = []byte("tail\n"), 100
		if got, want := read(40, 0), `{"from":100,"to":105,"text":"tail\n","rotated_bytes":60}`; got != want {
			t.Fatalf("a read of rotated output = %s, want %s", got, want)
		}

		f.end(id, domain.EndExited)
		f.clock.AdvanceTo(start.Add(domain.ListEndedWithin - time.Second))
		if got, want := read(100, 0), `{"from":100,"to":105,"text":"tail\n"}`; got != want {
			t.Fatalf("an ended stream before its release = %s, want %s", got, want)
		}

		noShell := f.scope("o1", "t1", "b1")
		noShell.Selection = tool.Selection{Mode: "agent", Groups: []string{}}
		if res := f.exec(noShell, toolsdomain.ToolMonitorOutput, readArgs(id, 0, 0)); res.Err == nil {
			t.Fatalf("non-shell agent run unexpectedly allowed MonitorOutput: %+v", res)
		}
	})
}

// Each refusal of MonitorOutput is an error result that says what is wrong
// in the model's terms.
func TestMonitorOutputErrors(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.open("o1", "t1", "b1")
		f.open("o2", "t3", "b3")
		id := f.stream("o1", "t1", "b1")
		sc := f.scope("o1", "t1", "b1")
		var timer struct {
			TaskID string `json:"task_id"`
		}
		if err := json.Unmarshal([]byte(ok(t, f.exec(sc, toolsdomain.ToolMonitor, `{"description":"d","prompt":"p","interval_ms":600000}`))), &timer); err != nil {
			t.Fatal(err)
		}
		refused := func(o kernel.OwnerID, tr kernel.TreeID, b kernel.BranchID, args, want string) {
			t.Helper()
			out := f.exec(f.scope(o, tr, b), toolsdomain.ToolMonitorOutput, args)
			if got := text(t, out); !out.IsError || !strings.Contains(got, want) {
				t.Errorf("%s = %s (error %v), want an error with %q", args, got, out.IsError, want)
			}
		}
		for _, c := range []struct{ args, want string }{
			{`{"from":0}`, "task_id is required"},
			{`{"task_id":"` + id + `"}`, "from is required"},
			{readArgs(id, -1, 0), "from is required"},
			{readArgs(id, 0, -3), "max_bytes is -3; it must be positive"},
			{`{"task_id":"` + id + `","from":"0"}`, "invalid MonitorOutput arguments"},
			{readArgs(id+"x", 0, 0), toolrt.ErrTaskNotFound.Error()},
			{readArgs(timer.TaskID, 0, 0), "is not a stream"},
		} {
			refused("o1", "t1", "b1", c.args, c.want)
		}
		refused("o2", "t3", "b3", readArgs(id, 0, 0), toolrt.ErrTaskNotFound.Error())

		f.world.data = []byte("€ build")
		refused("o1", "t1", "b1", readArgs(id, 0, 2), "max_bytes 2 cannot hold the character at byte 0")
		f.world.readErr = fmt.Errorf("dial: %w", execenv.ErrOffline)
		refused("o1", "t1", "b1", readArgs(id, 0, 0), "is offline; its output is still there")
		f.world.readErr, f.world.openErr = nil, envapp.ErrTargetGone
		refused("o1", "t1", "b1", readArgs(id, 0, 0), "is no longer available")

		f.world.openErr = nil
		f.end(id, domain.EndExited)
		f.clock.AdvanceTo(start.Add(domain.ListEndedWithin))
		refused("o1", "t1", "b1", readArgs(id, 0, 0), "was released")
	})
}

// A stream shows in MonitorList with the schedule "stream" and a command,
// and once its process exited, with the status "exited".
func TestMonitorListShowsAStream(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.open("o1", "t1", "b1")
		id := f.stream("o1", "t1", "b1")
		entry := func() domain.Entry {
			t.Helper()
			var body struct{ Monitors []domain.Entry }
			if err := json.Unmarshal([]byte(ok(t, f.exec(f.scope("o1", "t1", "b1"), toolsdomain.ToolMonitorList, "{}"))), &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Monitors) != 1 {
				t.Fatalf("MonitorList = %+v, want the stream", body.Monitors)
			}
			return body.Monitors[0]
		}
		if e := entry(); e.TaskID != id || e.Schedule != "stream" || !e.HasCommand || e.Status != "active" {
			t.Fatalf("the stream = %+v, want schedule stream, a command, active", e)
		}
		f.end(id, domain.EndExited)
		if e := entry(); e.Status != "exited" {
			t.Fatalf("the exited stream = %+v, want status exited", e)
		}
	})
}
