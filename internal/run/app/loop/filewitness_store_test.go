//go:build darwin || linux

package loop_test

import (
	"context"
	"os"
	"strings"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/fake"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/data/protocol"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
	"github.com/mochyai/mochy/internal/tool"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// upstream binds a chat model on the fake upstream srv.
type upstream struct{ srv *fakeoai.Server }

func (u upstream) Bind(ctx context.Context, _ modelapp.CallSpec) (modelapp.Bound, error) {
	m, err := protocol.Models{}.New(ctx, modeldomain.FormatOpenAI,
		modelapp.ModelConfig{BaseURL: u.srv.URL(), Upstream: "m"}, u.srv.Client().Transport)
	return modelapp.Bound{Model: m}, err
}

type oneWorld struct{ w execenv.World }

func (o oneWorld) Do(context.Context, kernel.BranchID) (execenv.World, error) {
	return o.w, nil
}

func fileCall(id, name, args string) fakeoai.Reply {
	return fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: id, Name: name, ArgPieces: []string{args}}}}
}

// TestReadWitnessRestoredFromHistory: a later attempt, in a process with
// its own catalog and no memory of the first, restores the witness from
// the persisted NodeMeta.File, so its Edit is allowed.
func TestReadWitnessRestoredFromHistory(t *testing.T) {
	matrix.Fresh(t, migrations, func(t *testing.T, fresh func(t *testing.T) store.DB) {
		testWitnessRestored(t, fresh(t))
	})
}

func testWitnessRestored(t *testing.T, db store.DB) {
	s := newSubject(t, db)
	b := fake.NewBackend(t.TempDir())
	ref, err := b.New().Ensure(t.Context(), "w", execenv.Spec{Owner: subjectOwner, Label: "t"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := b.New().Open(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	target, err := w.FS().Resolve(t.Context(), "f.txt")
	if err != nil || os.WriteFile(target.Path, []byte("first\nsecond\n"), 0o644) != nil {
		t.Fatal(err)
	}
	// Each input is a run of its own, as a message sent after a finished
	// run is.
	drive := func(run kernel.RunID, input string, steps ...fakeoai.Reply) {
		t.Helper()
		s.startRun(run)
		s.AddInput(input, 0)
		res, err := s.driver(t, b, w, upstream{fakeoai.New(t, steps...)}).Drive(t.Context(), loopapp.DriveInput{Spec: loopapp.AttemptSpec{
			Run: run, Exec: kernel.ExecID(run), Owner: subjectOwner, Tree: subjectTree, Branch: subjectBranch,
			RootRun: run, RootBranch: subjectBranch, AdmitKey: "k", Lease: s.TakeLease(),
			Config: loopapp.AttemptConfig{Selection: tool.Selection{Mode: "agent", Groups: []string{toolsapp.GroupFS}}}}})
		if err != nil || res.Kind != loopapp.Ended {
			t.Fatalf("Drive = %+v, %v", res, err)
		}
	}
	drive(subjectRun, "read it", fileCall("r1", toolsapp.ToolReadFile, `{"file_path":"f.txt","limit":1}`), fakeoai.Text("read"))
	drive("run2", "edit it", fileCall("e1", toolsapp.ToolEditFile, `{"file_path":"f.txt","old_string":"second","new_string":"SECOND"}`),
		fakeoai.Text("done"))
	got, err := os.ReadFile(target.Path)
	if err != nil || string(got) != "first\nSECOND\n" {
		h, _ := s.ReadMessages(t.Context(), subjectBranch)
		var results []string
		for _, n := range messagesOf(t, h) {
			if n.Msg.Role == "tool" {
				results = append(results, n.Msg.Content)
			}
		}
		t.Fatalf("file = %q, %v; results %s", got, err, strings.Join(results, " | "))
	}
}

// startRun hands the branch to run, its own root execution, as admission
// does once the run before it ended; subjectRun is already started.
func (s *subject) startRun(run kernel.RunID) {
	s.t.Helper()
	if run == subjectRun {
		return
	}
	exec := kernel.ExecID(run)
	err := s.d.Stores.Loop().InTx(s.t.Context(), func(ctx context.Context, tx store.Tx, _ *actapp.Listing) error {
		if _, err := query.Of(tx).Exec(`UPDATE execution_executions SET state = 'ended'
			WHERE branch = ? AND kind = 'run' AND id <> ?`, subjectBranch, string(exec)); err != nil {
			return err
		}
		p, err := runapp.EncodeAttempt(runapp.AttemptPayload{Run: run, Exec: exec, Branch: subjectBranch})
		if err != nil {
			return err
		}
		item, _, err := s.d.Stores.Work.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: runapp.KindAttempt,
			Key: workdomain.DedupeKey(run), Payload: p})
		if err != nil {
			return err
		}
		_, _, err = s.d.Exec.StartIn(ctx, s.d.Exec.Unit(tx), execapp.StartCmd{ID: exec, Kind: execdomain.KindRun,
			Delivery: execdomain.Foreground, Work: workdomain.ItemID(item), Owner: subjectOwner, Branch: subjectBranch, RootRun: run})
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

// driver is a Driver on s's stores with its own tool catalog over b.
func (s *subject) driver(t *testing.T, b *fake.Backend, w execenv.World, m upstream) *loopapp.Driver {
	t.Helper()
	cat, err := toolsapp.RegisterTools(t.Context(), toolsapp.Deps{Clock: wallclock.Clock{}, Worlds: b.New()},
		toolsapp.GeneralTools(toolsapp.GeneralDeps{}))
	if err != nil {
		t.Fatal(err)
	}
	p := loopapp.Ports{History: s.d.Stores.Conversation, Inputs: s.d.Stores.Inbox,
		Settlements: loopapp.Settlements{Inbox: s.d.Stores.Inbox, Exec: s.d.Exec}, Tools: cat,
		Worlds: oneWorld{w}, Execs: s.ToolExecs, Models: m, Files: cat, DB: s.d.DB}
	return loopapp.NewDriver(p, s.d.Stores.Loop(), nil, cat.Execute, loopapp.Options{})
}
