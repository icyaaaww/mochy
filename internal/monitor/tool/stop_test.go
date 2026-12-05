package tool_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	monitortool "github.com/mochyai/mochy/internal/monitor/tool"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/toolrt/taskstoptest"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Stopper keeps the TaskStop contract on both engines: the id Monitor
// returns stops it, stopping again answers the same, only the creating
// owner and tree may stop it, and an ended monitor answers its own end.
func TestStopperContract(t *testing.T) {
	t.Parallel()
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		taskstoptest.Run(t, func(t *testing.T) taskstoptest.Subject {
			f := newFx(t, db)
			return taskstoptest.Subject{
				Stopper: monitortool.Stopper{Svc: f.svc},
				Create: func(t *testing.T) (toolrt.Scope, string) {
					n := strconv.FormatInt(calls.Add(1), 10)
					o, tr, b := kernel.OwnerID("o"+n), kernel.TreeID("t"+n), kernel.BranchID("b"+n)
					f.open(o, tr, b)
					sc := f.scope(o, tr, b)
					return sc, taskID(t, ok(t, f.exec(sc, toolsdomain.ToolMonitor, `{"description":"d","prompt":"p","interval_ms":600000}`)))
				},
				End: func(t *testing.T, id string) string {
					f.end(id, domain.EndExpired)
					return string(domain.EndExpired)
				},
			}
		})
	})
}

// TaskStop reaches a monitor by the id Monitor returned: the stop's result
// has the shape TaskStop gives any task but a stopped command, a repeat
// answers the same, and the panel's list shows it cancelled. From another
// tree of the same owner, or another owner, it is a missing background
// task, and the monitor stays active.
func TestTaskStopStopsAMonitor(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.open("o1", "t1", "b1")
		f.open("o1", "t2", "b2")
		id := taskID(t, ok(t, f.exec(f.scope("o1", "t1", "b1"), toolsdomain.ToolMonitor,
			`{"description":"d","prompt":"p","interval_ms":600000}`)))
		stop := `{"task_id":"  ` + id + `  "}`
		notFound := `{"error":"background task not found"}`
		for _, sc := range []toolrt.Scope{f.scope("o1", "t2", "b2"), f.scope("o2", "t1", "b1")} {
			out := f.exec(sc, toolsdomain.ToolTaskStop, stop)
			if got := text(t, out); !out.IsError || got != notFound {
				t.Fatalf("TaskStop from owner %s tree %s = %s, want %s", sc.Owner, sc.Tree, got, notFound)
			}
		}
		if ms := f.list("o1", "t1"); len(ms) != 1 || !ms[0].Active() {
			t.Fatalf("a refused stop changed the monitor: %+v", ms)
		}
		want := `{"id":"` + id + `","tool":"Monitor","status":"cancelled"}`
		for range 2 {
			if got := ok(t, f.exec(f.scope("o1", "t1", "b1"), toolsdomain.ToolTaskStop, stop)); got != want {
				t.Fatalf("TaskStop = %s, want %s", got, want)
			}
		}
		if ms := f.list("o1", "t1"); len(ms) != 1 || ms[0].Status() != "cancelled" {
			t.Fatalf("after the stop: %+v", ms)
		}
		unknown := "m" + id[1:len(id)-1] + "0"
		if unknown == id {
			unknown = "m" + id[1:len(id)-1] + "1"
		}
		if out := f.exec(f.scope("o1", "t1", "b1"), toolsdomain.ToolTaskStop, `{"task_id":"`+unknown+`"}`); text(t, out) != notFound {
			t.Fatalf("TaskStop of an unknown monitor id = %s", text(t, out))
		}
	})
}

func taskID(t *testing.T, result string) string {
	t.Helper()
	var r struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal([]byte(result), &r); err != nil || r.TaskID == "" {
		t.Fatalf("Monitor result %s has no task_id: %v", result, err)
	}
	return r.TaskID
}
