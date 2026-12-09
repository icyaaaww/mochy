package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/tool"
)

// TestHiddenBranchExternalIsolationAndDeletedPreservation verifies:
//   - External writes/controls targeting a hidden branch fail with
//     ErrBranchNotFound / ErrRunNotFound / execdomain.ErrNotFound without
//     mutating or cancelling it.
//   - Deleted visible branches continue to return ErrBranchDeleted /
//     wire.ErrBranchDeleted on writes while preserving historical execution
//     reads (GetStatus, Lineage, Tasks).
//   - Normal forks and imported branches remain writable.
func TestHiddenBranchExternalIsolationAndDeletedPreservation(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		access := actapp.NewBranchAccess(d.DB, actapp.NewGetSessions(activitydata.New(d.DB).SessionEntries))
		cfg := validAgentConfig(t, false)
		adm := runapp.NewAdmission(d.Runs, d.Stores.Conversation, staticCfg{cfg}, d.Stores, ownKeys{}, textOnly{},
			runapp.WithBranchAccess(access))
		sn := runapp.NewSendNow(adm)
		queries := runapp.NewQueries(d.Runs)
		del := runapp.NewDeleteBranch(d.DeleteDeps())
		stop := runapp.NewStopByKey(d.Runs, nil, d.Exec)
		setTitle := convapp.NewSetTitle(d.Stores.ConvDeps())
		setPinned := convapp.NewSetPinned(d.Stores.ConvDeps())
		p := kernel.Principal{Owner: owner}

		// 1. Admit a hidden branch via PlanHidden + AdmitIn.
		hiddenCfg := validAgentConfig(t, true)
		plan, err := adm.PlanHidden(ctx, p, runapp.AdmitHiddenInput{
			Key: "hidden-iso-1", Message: text("internal"), Config: hiddenCfg,
		})
		if err != nil {
			t.Fatalf("PlanHidden: %v", err)
		}
		var hidden runapp.AdmitOutput
		if err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var err error
			hidden, err = adm.AdmitIn(ctx, tx, p, plan)
			return err
		}); err != nil {
			t.Fatalf("AdmitIn: %v", err)
		}

		// Queries & StopByKey refuse the hidden run.
		if _, err := queries.GetRun(ctx, p, hidden.Run); !errors.Is(err, rundomain.ErrRunNotFound) {
			t.Fatalf("GetRun(hidden) err = %v, want ErrRunNotFound", err)
		}
		if _, err := queries.BranchRun(ctx, p, hidden.Branch); !errors.Is(err, rundomain.ErrRunNotFound) {
			t.Fatalf("BranchRun(hidden) err = %v, want ErrRunNotFound", err)
		}
		if _, err := queries.ActiveOnBranch(ctx, p, hidden.Branch); !errors.Is(err, rundomain.ErrRunNotFound) {
			t.Fatalf("ActiveOnBranch(hidden) err = %v, want ErrRunNotFound", err)
		}
		if err := stop.Do(ctx, p, "hidden-iso-1"); !errors.Is(err, rundomain.ErrRunNotFound) {
			t.Fatalf("StopByKey(hidden) err = %v, want ErrRunNotFound", err)
		}
		// Execution public queries & public cancel refuse the hidden run.
		hiddenExec := kernel.ExecOf(hidden.Run)
		if _, err := d.Exec.GetStatus(ctx, p, hiddenExec); !errors.Is(err, execapp.ErrNotFound) {
			t.Fatalf("Exec.GetStatus(hidden) err = %v, want ErrNotFound", err)
		}
		if _, err := d.Exec.Lineage(ctx, p, hiddenExec); !errors.Is(err, execapp.ErrNotFound) {
			t.Fatalf("Exec.Lineage(hidden) err = %v, want ErrNotFound", err)
		}
		if _, err := d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: hiddenExec, PublicOnly: true, Reason: execdomain.UserStop}); !errors.Is(err, execapp.ErrNotFound) {
			t.Fatalf("Exec.Cancel(hidden, PublicOnly=true) err = %v, want ErrNotFound", err)
		}
		if tasks, err := d.Exec.Tasks(ctx, p, hidden.Tree); err != nil || len(tasks) != 0 {
			t.Fatalf("Exec.Tasks(hidden.Tree) = (%+v, %v), want empty", tasks, err)
		}

		// External writes & controls on the hidden branch return ErrBranchNotFound.
		if _, err := adm.Send(ctx, p, runapp.SendInput{Branch: hidden.Branch, Key: "ext-send", Message: text("hi")}); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("Send(hidden) err = %v, want ErrBranchNotFound", err)
		}
		if _, err := sn.Do(ctx, p, runapp.SendInput{Branch: hidden.Branch, Key: "ext-sn", Message: text("hi")}); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("SendNow.Do(hidden) err = %v, want ErrBranchNotFound", err)
		}
		if err := sn.TakeOver(ctx, p, hidden.Branch); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("SendNow.TakeOver(hidden) err = %v, want ErrBranchNotFound", err)
		}
		if _, err := adm.Regenerate(ctx, p, runapp.RegenerateInput{Branch: hidden.Branch, Key: "ext-regen"}); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("Regenerate(hidden) err = %v, want ErrBranchNotFound", err)
		}
		if _, err := adm.AdmitRun(ctx, p, runapp.AdmitRunInput{Target: rundomain.ForkFromRoot(hidden.Tree), Key: "ext-fork", Message: text("hi")}); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("AdmitRun(Fork hidden) err = %v, want ErrBranchNotFound", err)
		}
		if err := setTitle.Do(ctx, owner, hidden.Branch, convdomain.Title{Text: "x", Source: wire.TitleUser}); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("SetTitle(hidden) err = %v, want ErrBranchNotFound", err)
		}
		if err := setPinned.Do(ctx, owner, hidden.Branch, true); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("SetPinned(hidden) err = %v, want ErrBranchNotFound", err)
		}
		if _, err := del.DoVisible(ctx, owner, hidden.Branch); !errors.Is(err, convdomain.ErrBranchNotFound) {
			t.Fatalf("DeleteBranch.DoVisible(hidden) err = %v, want ErrBranchNotFound", err)
		}
		// Hidden branch and its active run must still be intact; trusted DeleteBranch.Do cleans it up.
		if rec, err := d.Runs.Get(ctx, hidden.Run); err != nil || rec.Ended() {
			t.Fatalf("hidden run was altered by blocked external calls: rec=%+v err=%v", rec, err)
		}
		if _, err := del.Do(ctx, owner, hidden.Branch); err != nil {
			t.Fatalf("trusted DeleteBranch.Do(hidden) err = %v", err)
		}

		// 2. Normal visible branch: fork succeeds, then delete -> deleted visible branch returns ErrBranchDeleted!
		vis, err := adm.AdmitRun(ctx, p, runapp.AdmitRunInput{Target: rundomain.NewTree(), Key: "vis-1", Message: text("hello")})
		if err != nil {
			t.Fatalf("AdmitRun(visible): %v", err)
		}
		in := claim(t, d, vis.Run, time.Minute)
		if err := d.EndRun(ctx, endPlan(t, d, vis.Run, in.Lease, rundomain.Completed())); err != nil {
			t.Fatalf("EndRun(visible): %v", err)
		}
		if _, err := adm.AdmitRun(ctx, p, runapp.AdmitRunInput{Target: rundomain.ForkFromRoot(vis.Tree), Key: "vis-fork", Message: text("forked")}); err != nil {
			t.Fatalf("AdmitRun(Fork visible): %v", err)
		}
		if _, err := del.DoVisible(ctx, owner, vis.Branch); err != nil {
			t.Fatalf("DeleteBranch.DoVisible(visible): %v", err)
		}
		if _, err := adm.Send(ctx, p, runapp.SendInput{Branch: vis.Branch, Key: "del-send", Message: text("after")}); !errors.Is(err, wire.ErrBranchDeleted) {
			t.Fatalf("Send(deleted visible) err = %v, want wire.ErrBranchDeleted", err)
		}
		if _, err := adm.Regenerate(ctx, p, runapp.RegenerateInput{Branch: vis.Branch, Key: "del-regen"}); !errors.Is(err, wire.ErrBranchDeleted) {
			t.Fatalf("Regenerate(deleted visible) err = %v, want wire.ErrBranchDeleted", err)
		}
		if err := setTitle.Do(ctx, owner, vis.Branch, convdomain.Title{Text: "y", Source: wire.TitleUser}); !errors.Is(err, convdomain.ErrBranchDeleted) {
			t.Fatalf("SetTitle(deleted visible) err = %v, want convdomain.ErrBranchDeleted", err)
		}
		if err := setPinned.Do(ctx, owner, vis.Branch, true); !errors.Is(err, convdomain.ErrBranchDeleted) {
			t.Fatalf("SetPinned(deleted visible) err = %v, want convdomain.ErrBranchDeleted", err)
		}
		// Historical execution reads & cancel on deleted visible branches stay readable.
		visExec := kernel.ExecOf(vis.Run)
		if _, err := d.Exec.GetStatus(ctx, p, visExec); err != nil {
			t.Fatalf("Exec.GetStatus(deleted visible) err = %v, want nil", err)
		}
		if _, err := d.Exec.Lineage(ctx, p, visExec); err != nil {
			t.Fatalf("Exec.Lineage(deleted visible) err = %v, want nil", err)
		}
		if _, err := d.Exec.Tasks(ctx, p, vis.Tree); err != nil {
			t.Fatalf("Exec.Tasks(deleted visible) err = %v, want nil", err)
		}
		if res, err := d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: visExec, PublicOnly: true, Reason: execdomain.UserStop}); err != nil || (res.State != execdomain.StateEnded && res.State != execdomain.StateDelivered) {
			t.Fatalf("Exec.Cancel(deleted visible, PublicOnly=true) = (%+v, %v), want ended/delivered", res, err)
		}

		// 3. Imported branch remains writable.
		imp := convapp.NewImport(d.Stores.ConvDeps(), d.DB.Process(), 0)
		rawNode, err := wire.Encode(wire.Node{ID: "imp-u1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "hi"}}})
		if err != nil {
			t.Fatal(err)
		}
		res, err := imp.Do(ctx, p, "src", 1, func(context.Context, int) (convapp.ImportItem, error) {
			return convapp.ImportItem{
				Key:           "imp-1",
				ImportContent: convdomain.ImportContent{Title: "Imported", Raw: []wire.RawEntry{rawNode}},
			}, nil
		})
		if err != nil || len(res) != 1 || res[0].Err != nil {
			t.Fatalf("Import.Do = (%+v, %v)", res, err)
		}
		if _, err := adm.Send(ctx, p, runapp.SendInput{Branch: res[0].Branch, Key: "imp-send", Message: text("follow-up")}); err != nil {
			t.Fatalf("Send(imported branch) err = %v, want nil", err)
		}
	})
}

// TestEndRunUnreadableConfigSafeTermination verifies EndRun never rolls back
// EndTree when r.Config.Body cannot be decoded; instead it logs an error,
// derives conservative RunProps from r.Kind, and delivers RunEnded with
// ConfigUnreadable=true.
func TestEndRunUnreadableConfigSafeTermination(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		var ended []rundomain.RunEnded
		d.RunEnded = []runapp.OnRunEnded{func(_ context.Context, _ store.Tx, e rundomain.RunEnded) error {
			ended = append(ended, e)
			return nil
		}}

		adm := runapp.NewAdmission(d.Runs, d.Stores.Conversation, staticCfg{validAgentConfig(t, false)}, d.Stores, ownKeys{}, textOnly{})
		out, err := adm.AdmitRun(ctx, kernel.Principal{Owner: owner}, runapp.AdmitRunInput{
			Target: rundomain.NewTree(), Key: "bad-cfg-end", Message: text("hi"),
		})
		if err != nil {
			t.Fatal(err)
		}
		in := claim(t, d, out.Run, time.Minute)
		p := endPlan(t, d, out.Run, in.Lease, rundomain.Completed())
		// Corrupt the frozen config snapshot bytes on the RunEndPlan record.
		p.Run.Config.Body = []byte("{corrupt-json")
		if err := d.EndRun(ctx, p); err != nil {
			t.Fatalf("EndRun with corrupt config failed: %v", err)
		}
		if len(ended) != 1 || !ended[0].ConfigUnreadable || ended[0].Run != out.Run {
			t.Fatalf("RunEnded = %+v, want single event with ConfigUnreadable=true", ended)
		}
	})
}

func validAgentConfig(t *testing.T, hidden bool) rundomain.ConfigSnapshot {
	t.Helper()
	rc := agentdomain.RunConfig{
		Model:        "m1",
		Mode:         agentdomain.ModeAgent,
		Instructions: "test",
		Hidden:       hidden,
	}
	if hidden {
		rc.Source = agentdomain.PresetRef{Kind: agentdomain.RefBuiltin, ID: rundomain.MaintenancePresetID}
	}
	body, err := agentapp.EncodeRunConfig(rc, nil)
	if err != nil {
		t.Fatal(err)
	}
	return rundomain.ConfigSnapshot{Body: body, Mode: rc.Mode}
}

// TestHiddenBranchRefusesSendMessageAndDelegateWhileDelegatedChildResumes
// verifies:
//   - SendMessage targeting a hidden branch is refused without delivering to
//     the hidden branch or mutating its active run.
//   - Delegate resuming a hidden branch is refused without admitting a run on
//     the hidden branch.
//   - Positive regression: Delegate resuming an earlier delegated child branch
//     created by the same parent conversation still succeeds.
func TestHiddenBranchRefusesSendMessageAndDelegateWhileDelegatedChildResumes(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		access := actapp.NewBranchAccess(r.DB, actapp.NewGetSessions(activitydata.New(r.DB).SessionEntries))
		p := kernel.Principal{Owner: owner}
		adm := runapp.NewAdmission(r.Runs, r.Stores.Conversation, nil, r.Stores, nil, nil, runapp.WithBranchAccess(access))

		// 1. Admit a hidden branch.
		plan, err := adm.PlanHidden(ctx, p, runapp.AdmitHiddenInput{
			Key: "hidden-msg-del-1", Message: text("internal"), Config: validAgentConfig(t, true),
		})
		if err != nil {
			t.Fatalf("PlanHidden: %v", err)
		}
		var hidden runapp.AdmitOutput
		if err := r.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var aerr error
			hidden, aerr = adm.AdmitIn(ctx, tx, p, plan)
			return aerr
		}); err != nil {
			t.Fatalf("AdmitIn: %v", err)
		}

		// Helper running one attempt with BranchAccess wired.
		runWithAccess := func(att runapp.Attempt) runapp.AttemptResult {
			deps := r.attemptDeps()
			deps.Access = access
			res, err := runapp.NewAttempts(deps).RunAttempt(ctx, att)
			if err != nil {
				t.Fatalf("RunAttempt(%s): %v", att.Run, err)
			}
			return res
		}

		// 2. Visible parent attempts SendMessage -> hidden.Branch AND Delegate(Session=hidden.Branch).
		w := answered(t, r.fx, "vis-parent-1")
		parent, lease := w.Ref.Run, w.Ref.Lease
		sendIntent, err := json.Marshal(runapp.MessageIntent{To: hidden.Branch, Message: "poke hidden"})
		if err != nil {
			t.Fatal(err)
		}
		delHiddenIntent, err := runapp.EncodeIntent(runapp.DelegationIntent{Task: "resume hidden", Session: hidden.Branch})
		if err != nil {
			t.Fatal(err)
		}
		runsBefore := r.runCount(t)
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) {
			return loop.DriveResult{
				Kind: loop.Parked,
				Outcome: ldomain.AttemptOutcome{
					Delegations: []tool.Deferred{
						{
							Kind:   tool.DeferSessionMessage,
							Pos:    tool.Pos{Path: "c-msg", Index: 0},
							Exec:   kernel.DeriveExecID(string(parent), kernel.Pos{Round: 1, Index: 0}),
							Intent: sendIntent,
						},
						{
							Kind:   tool.DeferDelegation,
							Pos:    tool.Pos{Path: "c-del", Index: 1},
							Exec:   kernel.DeriveExecID(string(parent), kernel.Pos{Round: 1, Index: 1}),
							Intent: delHiddenIntent,
						},
					},
				},
			}, nil
		}
		res := runWithAccess(runapp.Attempt{Run: parent, Lease: lease})
		if res.Kind != runapp.ResultWait {
			t.Fatalf("refused hidden SendMessage/Delegate result = %+v, want ResultWait (settled as tool errors)", res)
		}
		if r.runCount(t) != runsBefore {
			t.Fatalf("refused hidden calls admitted %d unexpected runs", r.runCount(t)-runsBefore)
		}
		if r.pendingTurns(t, hidden.Branch) != 0 {
			t.Fatalf("SendMessage leaked %d inbox turns onto hidden branch", r.pendingTurns(t, hidden.Branch))
		}
		if rec, err := r.Runs.Get(ctx, hidden.Run); err != nil || rec.Ended() {
			t.Fatalf("hidden run altered after refused calls: rec=%+v err=%v", rec, err)
		}

		// 3. Positive case: Delegate creates a delegated child branch, child finishes,
		// then Delegate resumes that delegated child branch cleanly.
		spawnIntent, err := runapp.EncodeIntent(runapp.DelegationIntent{Task: "summarize", Title: "Summarize"})
		if err != nil {
			t.Fatal(err)
		}
		spawnExec := kernel.DeriveExecID(string(parent), kernel.Pos{Round: 2, Index: 0})
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) {
			return loop.DriveResult{
				Kind: loop.Parked,
				Outcome: ldomain.AttemptOutcome{
					Delegations: []tool.Deferred{{
						Kind:   tool.DeferDelegation,
						Pos:    tool.Pos{Path: "c-spawn", Index: 0},
						Exec:   spawnExec,
						Intent: spawnIntent,
					}},
				},
			}, nil
		}
		if res := runWithAccess(runapp.Attempt{Run: parent, Lease: lease}); res.Kind != runapp.ResultWait {
			t.Fatalf("spawn delegate result = %+v, want ResultWait", res)
		}
		childRun := r.run(t, kernel.RunOf(spawnExec))
		r.drive = drivesDone
		if res := runWithAccess(runapp.Attempt{Run: childRun.ID, Lease: r.lease(t, childRun.ID)}); res.Kind != runapp.ResultDone {
			t.Fatalf("first child run result = %+v, want ResultDone", res)
		}
		resumeIntent, err := runapp.EncodeIntent(runapp.DelegationIntent{Task: "continue work", Session: childRun.Branch})
		if err != nil {
			t.Fatal(err)
		}
		resumeExec := kernel.DeriveExecID(string(parent), kernel.Pos{Round: 3, Index: 0})
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) {
			return loop.DriveResult{
				Kind: loop.Parked,
				Outcome: ldomain.AttemptOutcome{
					Delegations: []tool.Deferred{{
						Kind:   tool.DeferDelegation,
						Pos:    tool.Pos{Path: "c-resume", Index: 0},
						Exec:   resumeExec,
						Intent: resumeIntent,
					}},
				},
			}, nil
		}
		if res := runWithAccess(runapp.Attempt{Run: parent, Lease: lease}); res.Kind != runapp.ResultWait {
			t.Fatalf("resume delegated child result = %+v, want ResultWait", res)
		}
		resumedChild := r.run(t, kernel.RunOf(resumeExec))
		if resumedChild.Branch != childRun.Branch || resumedChild.Kind != rundomain.KindDelegated {
			t.Fatalf("resumed child = %+v, want delegated run on branch %s", resumedChild, childRun.Branch)
		}
	})
}

// TestStopByKeyOutageNeverCancelsLegacyHiddenRun verifies that during a DB
// outage, StopByKey still refuses to cancel a locally running legacy hidden
// run (whose execution ID matches UserRootExec(owner, key)) because only
// confirmed-public attempts call StopWatch.MarkPublic.
func TestStopByKeyOutageNeverCancelsLegacyHiddenRun(t *testing.T) {
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		var down atomic.Bool
		r := newRig(t, newDepsAs(t, downDB{DB: db, down: &down}, nil))
		key := rundomain.AdmitKey("legacy-hidden-outage")
		execID := rundomain.UserRootExec(owner, key)
		runID := kernel.RunOf(execID)
		cfg := validAgentConfig(t, false)
		plan := runapp.AdmissionPlan{
			Owner: owner, Tree: "t-leg-hid", Branch: "b-leg-hid", RootBranch: "b-leg-hid",
			Key: key, Target: rundomain.NewTree(), Config: cfg,
			Run: &rundomain.Record{
				ID: runID, Owner: owner, Tree: "t-leg-hid", Branch: "b-leg-hid",
				Kind: rundomain.KindMemoryMaintenance, AdmitKey: key,
				Lineage: rundomain.Lineage{Root: runID, RootBranch: "b-leg-hid"},
				Config:  cfg, AdmittedAt: r.Clock.Now(),
			},
		}
		if _, err := r.Stores.Admit(ctx, plan); err != nil {
			t.Fatalf("admit legacy hidden run: %v", err)
		}
		lease := r.lease(t, runID)
		entered := make(chan struct{})
		releaseDrive := make(chan struct{})
		stoppedByOutage := make(chan bool, 1)
		deps := r.attemptDeps()
		deps.Drive = func(dctx context.Context, _ loop.DriveInput) (loop.DriveResult, error) {
			close(entered)
			select {
			case <-dctx.Done():
				stoppedByOutage <- true
				return loop.DriveResult{Kind: loop.Stopped}, nil
			case <-releaseDrive:
				stoppedByOutage <- false
				return ended(ldomain.OutcomeDone), nil
			}
		}
		done := make(chan error, 1)
		go func() {
			_, err := runapp.NewAttempts(deps).RunAttempt(ctx, runapp.Attempt{Run: runID, Owner: owner, Lease: lease})
			done <- err
		}()
		<-entered

		down.Store(true)
		stop := runapp.NewStopByKey(r.Runs, nil, r.Exec)
		if err := stop.Do(ctx, p1, key); !errors.Is(err, errDown) {
			t.Fatalf("StopByKey during outage = %v, want %v", err, errDown)
		}
		down.Store(false)
		close(releaseDrive)
		if <-stoppedByOutage {
			t.Fatal("StopByKey during DB outage cancelled a locally running legacy hidden run")
		}
		if err := <-done; err != nil {
			t.Fatalf("hidden attempt err = %v", err)
		}
	})
}

type staticCfg struct{ snap rundomain.ConfigSnapshot }

func (s staticCfg) Resolve(context.Context, kernel.OwnerID, kernel.BranchID, *runapp.AgentSelection) (rundomain.ConfigSnapshot, error) {
	return s.snap, nil
}
