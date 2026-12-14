package app_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/data/skilldir"
	agentsql "github.com/mochyai/mochy/internal/agent/data/sql"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/work/data"
)

type manualClock struct {
	wallclock.Clock
	t time.Time
}

func (c *manualClock) Now() time.Time { return c.t }

type multiModelCaps struct {
	caps map[modeldomain.ModelID]modelapp.Capabilities
}

func (m *multiModelCaps) Capabilities(_ context.Context, _ kernel.OwnerID, id modeldomain.ModelID) (modelapp.Capabilities, error) {
	c, ok := m.caps[id]
	if !ok {
		return modelapp.Capabilities{}, modelapp.ErrNotFound
	}
	return c, nil
}

func (m *multiModelCaps) Has(_ context.Context, _ kernel.OwnerID, _ string) (bool, error) {
	return true, nil
}

type selectionRig struct {
	fx
	agentStore *agentsql.Store
	selClock   *manualClock
	models     *multiModelCaps
	resolve    *agentapp.ResolveRunConfig
	selections *agentapp.BranchSelectionService
	configs    *runapp.Configs
	admission  *runapp.Admission
	wakes      *runapp.Wakes
}

func newSelectionRig(t *testing.T, db store.DB) *selectionRig {
	t.Helper()
	clk := wallclock.Clock{}
	ws := data.New(db, data.Options{Kinds: kinds})
	d := newFx(t, db, clk, ws, nil, executionBatchOff())
	agentSt := agentsql.New(db, clk)
	d.Stores.Agent = agentSt.Bind

	mc := &multiModelCaps{caps: map[modeldomain.ModelID]modelapp.Capabilities{
		"m-text": {
			Key: "m-text", Name: "Text Model",
			In: []modeldomain.Modality{modeldomain.ModalityText}, Out: []modeldomain.Modality{modeldomain.ModalityText},
			ContextWindow: 128000, SupportsTools: true,
		},
		"m-text-2": {
			Key: "m-text-2", Name: "Text Model 2",
			In: []modeldomain.Modality{modeldomain.ModalityText}, Out: []modeldomain.Modality{modeldomain.ModalityText},
			ContextWindow: 128000, SupportsTools: true,
		},
		"m-image": {
			Key: "m-image", Name: "Pure Image Model",
			In: []modeldomain.Modality{modeldomain.ModalityText}, Out: []modeldomain.Modality{modeldomain.ModalityImage},
			Image: &modeldomain.ImageCapabilities{},
		},
	}}
	for id, c := range mc.caps {
		if id != "m-image" {
			c.Thinking.Levels = []kernel.ThinkingLevel{kernel.ThinkingOff, kernel.ThinkingHigh}
			c.Thinking.Default = kernel.ThinkingOff
			mc.caps[id] = c
		}
	}

	resolve := agentapp.NewResolveRunConfig(agentSt, db, agentSt.Bind, mc, groupsFake{}, skilldir.Open(""), noUserSkills{})
	selClock := &manualClock{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	sels := agentapp.NewBranchSelectionService(resolve, db, agentSt.Bind, selClock)
	cfgs := &runapp.Configs{
		Agents:     resolve,
		Selections: sels,
		Runs:       d.Runs,
		FgWindow:   time.Minute,
	}
	adm := runapp.NewAdmission(d.Runs, d.Stores.Conversation, cfgs, d.Stores, ownKeys{}, mc)
	wakes := runapp.NewWakes(adm, d.Stores.Inbox)
	return &selectionRig{
		fx:         d,
		agentStore: agentSt,
		selClock:   selClock,
		models:     mc,
		resolve:    resolve,
		selections: sels,
		configs:    cfgs,
		admission:  adm,
		wakes:      wakes,
	}
}

func (sr *selectionRig) createPreset(t *testing.T, id agentdomain.PresetID, spec agentdomain.Spec) agentdomain.Preset {
	t.Helper()
	p, _, err := agentdomain.NewPreset(owner, id, spec)
	if err != nil {
		t.Fatal(err)
	}
	out, err := sr.agentStore.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (sr *selectionRig) finishRun(t *testing.T, runID kernel.RunID, addAssistant bool) {
	t.Helper()
	in := claim(t, sr.fx, runID, time.Minute)
	w := runWrite(t, sr.fx, runID, in.Lease)
	open(t, sr.fx, w)
	if addAssistant {
		got, err := writes(sr.fx).ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: pending(t, sr.fx, w.Branch, inboxdomain.RoundBoundary)}, nil, nil)
		if err != nil {
			t.Fatalf("ClaimInputs: %v", err)
		}
		w.Expected = got.Head
		res, err := writes(sr.fx).CommitRound(ctx, w, assistant(w, "a-"+string(runID)))
		if err != nil {
			t.Fatalf("CommitRound: %v", err)
		}
		w.Expected = res.Head
	}
	if err := sr.EndRun(ctx, endPlan(t, sr.fx, runID, in.Lease, rundomain.Completed())); err != nil {
		t.Fatalf("EndRun: %v", err)
	}
}

func (sr *selectionRig) notice(t *testing.T, b kernel.BranchID, key string) {
	t.Helper()
	(&rig{fx: sr.fx}).notice(t, b, key)
}

func (sr *selectionRig) startTree(t *testing.T, key rundomain.AdmitKey, textMsg string, agent *runapp.AgentSelection) runapp.AdmitOutput {
	t.Helper()
	out, err := sr.admission.AdmitRun(ctx, p1, runapp.AdmitRunInput{
		Target:  rundomain.NewTree(),
		Key:     key,
		Message: text(textMsg),
		Agent:   agent,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (sr *selectionRig) decodeLast(t *testing.T, b kernel.BranchID) (rundomain.Record, agentdomain.RunConfig) {
	t.Helper()
	last, err := sr.Runs.Last(ctx, b)
	if err != nil || last == nil {
		t.Fatalf("Runs.Last(%s) = %+v, %v", b, last, err)
	}
	cfg, err := agentapp.DecodeRunConfig(last.Config.Body)
	if err != nil {
		t.Fatal(err)
	}
	return *last, cfg
}

func selectionMigrations() []store.Migrations {
	out := make([]store.Migrations, 0, len(migrations)+1)
	out = append(out, migrations...)
	out = append(out, agentsql.Migrations())
	return out
}

// TestBranchSelectionWakePriorityAndFallback verifies all 4 resolution tiers
// on notice wake, live preset re-resolution, fallback when preset/model is
// deleted, and that idle PUT emits no inbox item or wake run.
func TestBranchSelectionWakePriorityAndFallback(t *testing.T) {
	t.Parallel()
	matrix.One(t, selectionMigrations(), func(t *testing.T, db store.DB) {
		sr := newSelectionRig(t, db)
		p := sr.createPreset(t, "p1", agentdomain.Spec{
			Name:         "Assistant",
			Mode:         agentdomain.ModeAgent,
			Model:        "m-text",
			Instructions: "v1 instructions",
			ToolGroups:   []string{"web"},
		})

		// Start a branch using preset p1.
		first := sr.startTree(t, "start-1", "hello", &runapp.AgentSelection{PresetID: "p1"})
		sr.finishRun(t, first.Run, true)
		b := first.Branch
		r1, cfg1 := sr.decodeLast(t, b)
		if cfg1.Instructions != "v1 instructions" || cfg1.ImageModel != "" {
			t.Fatalf("r1 cfg = %+v", cfg1)
		}

		// Tier 2a: PUT branch selection (UpdatedAt > r1.AdmittedAt) adds image tool + image_model.
		sr.selClock.t = r1.AdmittedAt.Add(time.Second)
		tools := []string{"web", "image"}
		img := "m-image"
		saved, err := sr.configs.PutSelection(ctx, owner, b, agentapp.RunSelection{
			PresetID:   "p1",
			Tools:      &tools,
			ImageModel: &img,
		}, 0)
		if err != nil {
			t.Fatalf("PutSelection: %v", err)
		}
		// Idle PUT must not create inbox items or wake runs.
		if pending, err := sr.Stores.Inbox.Pending(ctx, b); err != nil || len(pending) != 0 {
			t.Fatalf("pending after idle PUT = %d, %v; want 0", len(pending), err)
		}
		if last, err := sr.Runs.Last(ctx, b); err != nil || last.ID != r1.ID {
			t.Fatalf("idle PUT admitted unexpected run %+v", last)
		}

		// Also update live preset instructions; notice wake must see BOTH branch selection AND live preset.
		nextSpec := p.Spec()
		nextSpec.Instructions = "v2 live instructions"
		updated, _, err := p.Update(nextSpec)
		if err != nil {
			t.Fatal(err)
		}
		p, err = sr.agentStore.Save(ctx, p.Owner(), p.ID(), p.Version(), updated.Spec())
		if err != nil {
			t.Fatal(err)
		}

		sr.notice(t, b, "n-1")
		if err := sr.wakes.WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: b}, "w-1"); err != nil {
			t.Fatal(err)
		}
		r2, cfg2 := sr.decodeLast(t, b)
		if r2.Kind != rundomain.KindWake || cfg2.Instructions != "v2 live instructions" || cfg2.ImageModel != "m-image" || !slices.Equal(cfg2.ToolGroups, []string{"web", "image"}) {
			t.Fatalf("Tier 2a wake cfg = %+v (kind=%s)", cfg2, r2.Kind)
		}
		sr.finishRun(t, r2.ID, true)

		// Tier 2b: A newer user Send (AdmittedAt > branchRow.UpdatedAt) with a different selection wins over older branch row,
		// and a subsequent notice wake still re-resolves that run's selection against live preset edits.
		sr.selClock.t = r2.AdmittedAt.Add(-10 * time.Second)
		if _, err := sr.configs.PutSelection(ctx, owner, b, agentapp.RunSelection{
			PresetID: "p1",
			Model:    "m-text-2",
		}, saved.Version); err != nil {
			t.Fatal(err)
		}
		send2, err := sr.admission.Send(ctx, p1, runapp.SendInput{
			Branch:  b,
			Key:     "send-2",
			Message: text("next"),
			Agent:   &runapp.AgentSelection{PresetID: "p1", Model: "m-text"},
		})
		if err != nil {
			t.Fatal(err)
		}
		sr.finishRun(t, send2.Run, true)

		// Edit preset again; notice wake should re-resolve send2's recorded selection (m-text, not older branch row m-text-2) with v3 instructions.
		nextSpec = p.Spec()
		nextSpec.Instructions = "v3 live instructions"
		updated, _, err = p.Update(nextSpec)
		if err != nil {
			t.Fatal(err)
		}
		p, err = sr.agentStore.Save(ctx, p.Owner(), p.ID(), p.Version(), updated.Spec())
		if err != nil {
			t.Fatal(err)
		}
		sr.notice(t, b, "n-2")
		if err := sr.wakes.WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: b}, "w-2"); err != nil {
			t.Fatal(err)
		}
		r3, cfg3 := sr.decodeLast(t, b)
		if cfg3.Model != "m-text" || cfg3.Instructions != "v3 live instructions" {
			t.Fatalf("Tier 2b wake cfg = %+v, want model=m-text and v3 instructions", cfg3)
		}
		sr.finishRun(t, r3.ID, true)

		// Tier 1: A queued Turn's own config wins over a newer branch selection.
		sr.selClock.t = r3.AdmittedAt.Add(time.Minute)
		if _, err := sr.configs.PutSelection(ctx, owner, b, agentapp.RunSelection{
			PresetID: "p1",
			Model:    "m-text-2",
		}, saved.Version+1); err != nil {
			t.Fatal(err)
		}
		if _, err := sr.admission.Send(ctx, p1, runapp.SendInput{
			Branch:  b,
			Key:     "q-turn",
			Message: text("queued user turn"),
			Queue:   true,
			Agent:   &runapp.AgentSelection{PresetID: "p1", Model: "m-text", Chat: true},
		}); err != nil {
			t.Fatal(err)
		}
		if err := sr.wakes.WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: b}, "w-3"); err != nil {
			t.Fatal(err)
		}
		r4, cfg4 := sr.decodeLast(t, b)
		if cfg4.Mode != agentdomain.ModeChat || cfg4.Model != "m-text" {
			t.Fatalf("Tier 1 turn config did not win: %+v", cfg4)
		}
		sr.finishRun(t, r4.ID, true)

		// Tier 4: Delete preset p1; notice wake must fall back to last.Config instead of failing.
		if err := sr.agentStore.Delete(ctx, owner, "p1", p.Version()); err != nil {
			t.Fatal(err)
		}
		sr.notice(t, b, "n-fallback")
		if err := sr.wakes.WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: b}, "w-4"); err != nil {
			t.Fatalf("Tier 4 fallback wake failed: %v", err)
		}
		r5, _ := sr.decodeLast(t, b)
		if r5.ID == r4.ID || !bytes.Equal(r5.Config.Body, r4.Config.Body) {
			t.Fatalf("Tier 4 fallback did not reuse last.Config: r5=%s r4=%s", r5.ID, r4.ID)
		}
	})
}

// TestWakePureImageGuardFollowsResolvedSelection verifies M3 in both directions:
// switching from text->pure-image blocks notice wake, and pure-image->text allows it.
func TestWakePureImageGuardFollowsResolvedSelection(t *testing.T) {
	t.Parallel()
	matrix.One(t, selectionMigrations(), func(t *testing.T, db store.DB) {
		sr := newSelectionRig(t, db)
		sr.createPreset(t, "p1", agentdomain.Spec{
			Name:  "Helper",
			Mode:  agentdomain.ModeAgent,
			Model: "m-text",
		})

		// Direction 1: Last run was text LLM -> branch selection switches to pure-image -> notice wake blocked.
		first := sr.startTree(t, "img-dir-1", "hello", &runapp.AgentSelection{PresetID: "p1"})
		sr.finishRun(t, first.Run, true)
		r1, _ := sr.decodeLast(t, first.Branch)
		sr.selClock.t = r1.AdmittedAt.Add(time.Second)
		if _, err := sr.configs.PutSelection(ctx, owner, first.Branch, agentapp.RunSelection{
			PresetID: agentdomain.BuiltinPrefix + "chat",
			Model:    "m-image",
		}, 0); err != nil {
			t.Fatal(err)
		}
		sr.notice(t, first.Branch, "n-block")
		if err := sr.wakes.WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: first.Branch}, "w-block"); err != nil {
			t.Fatal(err)
		}
		if last, err := sr.Runs.Last(ctx, first.Branch); err != nil || last.ID != r1.ID {
			t.Fatalf("text->pure-image should block notice wake, got new run %+v", last)
		}

		// Direction 2: Last run was pure-image -> branch selection switches to text LLM -> notice wake allowed.
		second := sr.startTree(t, "img-dir-2", "draw a cat", &runapp.AgentSelection{PresetID: agentdomain.BuiltinPrefix + "chat", Model: "m-image"})
		sr.finishRun(t, second.Run, true)
		r2, _ := sr.decodeLast(t, second.Branch)
		sr.selClock.t = r2.AdmittedAt.Add(time.Second)
		if _, err := sr.configs.PutSelection(ctx, owner, second.Branch, agentapp.RunSelection{
			PresetID: "p1",
			Model:    "m-text",
		}, 0); err != nil {
			t.Fatal(err)
		}
		sr.notice(t, second.Branch, "n-allow")
		if err := sr.wakes.WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: second.Branch}, "w-allow"); err != nil {
			t.Fatal(err)
		}
		r3, cfg3 := sr.decodeLast(t, second.Branch)
		if r3.ID == r2.ID || r3.Kind != rundomain.KindWake || cfg3.Model != "m-text" {
			t.Fatalf("pure-image->text should allow notice wake, got run %+v cfg %+v", r3, cfg3)
		}
	})
}

// TestContinueCompactAndDeleteBranchWithSelection verifies M5 (continue and
// compact with nil Agent re-resolve branch selection) and M8 (DeleteBranch
// purges agent_branch_selections atomically).
func TestContinueCompactAndDeleteBranchWithSelection(t *testing.T) {
	t.Parallel()
	matrix.One(t, selectionMigrations(), func(t *testing.T, db store.DB) {
		sr := newSelectionRig(t, db)
		sr.createPreset(t, "p1", agentdomain.Spec{
			Name:         "Helper",
			Mode:         agentdomain.ModeAgent,
			Model:        "m-text",
			Instructions: "base",
		})

		first := sr.startTree(t, "cc-1", "hi", &runapp.AgentSelection{PresetID: "p1", Model: "m-text"})
		sr.finishRun(t, first.Run, true)
		r1, _ := sr.decodeLast(t, first.Branch)

		sr.selClock.t = r1.AdmittedAt.Add(time.Second)
		if _, err := sr.configs.PutSelection(ctx, owner, first.Branch, agentapp.RunSelection{
			PresetID: "p1",
			Model:    "m-text-2",
		}, 0); err != nil {
			t.Fatal(err)
		}

		// Compact with Agent == nil re-resolves from branch selection.
		comp, err := sr.admission.Compact(ctx, p1, runapp.CompactInput{
			Branch: first.Branch,
			Key:    "compact-1",
		})
		if err != nil {
			t.Fatalf("Compact: %v", err)
		}
		_, cfgComp := sr.decodeLast(t, first.Branch)
		if cfgComp.Model != "m-text-2" {
			t.Fatalf("Compact(nil Agent) model = %q, want m-text-2", cfgComp.Model)
		}
		sr.finishRun(t, comp.Run, false)

		// Continue with Agent == nil re-resolves from branch selection.
		sr.selClock.t = r1.AdmittedAt.Add(time.Hour)
		if _, err := sr.configs.PutSelection(ctx, owner, first.Branch, agentapp.RunSelection{
			PresetID: "p1",
			Model:    "m-text",
		}, 1); err != nil {
			t.Fatal(err)
		}
		// Mark last run failed so Continue is allowed.
		sendFail, err := sr.admission.Send(ctx, p1, runapp.SendInput{
			Branch:  first.Branch,
			Key:     "send-fail",
			Message: text("try"),
			Agent:   &runapp.AgentSelection{PresetID: "p1", Model: "m-text-2"},
		})
		if err != nil {
			t.Fatal(err)
		}
		in := claim(t, sr.fx, sendFail.Run, time.Minute)
		if err := sr.EndRun(ctx, endPlan(t, sr.fx, sendFail.Run, in.Lease, rundomain.Failed("internal"))); err != nil {
			t.Fatal(err)
		}

		cont, err := sr.admission.ContinueWith(ctx, p1, runapp.ContinueInput{
			Branch: first.Branch,
			Key:    "cont-1",
		})
		if err != nil {
			t.Fatalf("Continue: %v", err)
		}
		_, cfgCont := sr.decodeLast(t, first.Branch)
		if cfgCont.Model != "m-text" {
			t.Fatalf("Continue(nil Agent) model = %q, want m-text (from newer branch selection)", cfgCont.Model)
		}
		sr.finishRun(t, cont.Run, true)

		// DeleteBranch purges stored branch selection atomically.
		if _, err := deleteBranch(sr.fx).Do(ctx, owner, first.Branch); err != nil {
			t.Fatal(err)
		}
		got, err := sr.selections.Get(ctx, owner, first.Branch)
		if err != nil || got != nil {
			t.Fatalf("branch selection after DeleteBranch = %+v, %v; want nil, nil", got, err)
		}
	})
}

// TestEffectiveSelectionVersionPreservedWhenRunWins verifies that GetSelection
// returns the branch row's stored CAS version even when from == "run".
func TestEffectiveSelectionVersionPreservedWhenRunWins(t *testing.T) {
	t.Parallel()
	matrix.One(t, selectionMigrations(), func(t *testing.T, db store.DB) {
		sr := newSelectionRig(t, db)
		sr.createPreset(t, "p1", agentdomain.Spec{Name: "Helper", Mode: agentdomain.ModeAgent, Model: "m-text"})

		first := sr.startTree(t, "ver-1", "hi", &runapp.AgentSelection{PresetID: "p1", Model: "m-text"})
		sr.finishRun(t, first.Run, true)
		r1, _ := sr.decodeLast(t, first.Branch)

		// Save branch row with older timestamp than r1.AdmittedAt.
		sr.selClock.t = r1.AdmittedAt.Add(-time.Minute)
		if _, err := sr.configs.PutSelection(ctx, owner, first.Branch, agentapp.RunSelection{
			PresetID: "p1",
			Model:    "m-text-2",
		}, 0); err != nil {
			t.Fatal(err)
		}

		view, err := sr.configs.GetSelection(ctx, owner, first.Branch)
		if err != nil {
			t.Fatal(err)
		}
		if view.From != runapp.SelectionFromRun || view.Version != 1 || view.Selection == nil || view.Selection.Model != "m-text" {
			t.Fatalf("GetSelection = %+v, want from=run version=1 model=m-text", view)
		}

		// Using view.Version (1) for the next PUT succeeds; using 0 conflicts.
		if _, err := sr.configs.PutSelection(ctx, owner, first.Branch, agentapp.RunSelection{
			PresetID: "p1", Model: "m-text-2",
		}, 0); !errors.Is(err, agentdomain.ErrConflict) {
			t.Fatalf("PUT with 0 when row exists: err = %v, want ErrConflict", err)
		}
		sr.selClock.t = r1.AdmittedAt.Add(time.Minute)
		if saved, err := sr.configs.PutSelection(ctx, owner, first.Branch, agentapp.RunSelection{
			PresetID: "p1", Model: "m-text-2",
		}, view.Version); err != nil || saved.Version != 2 {
			t.Fatalf("PUT with view.Version=%d: saved=%+v err=%v", view.Version, saved, err)
		}
	})
}

// TestLegacySnapshotWakeReusesLastConfig verifies Tier 3: when the last run's
// snapshot predates selection recording and no branch row exists, GetSelection
// reports from="legacy" and notice wake reuses last.Config verbatim.
func TestLegacySnapshotWakeReusesLastConfig(t *testing.T) {
	t.Parallel()
	matrix.One(t, selectionMigrations(), func(t *testing.T, db store.DB) {
		sr := newSelectionRig(t, db)
		// answered uses EncodeRunConfig (legacy v1 snapshot with no "selection" field).
		w := answered(t, sr.fx, "legacy")
		if err := sr.EndRun(ctx, endPlan(t, sr.fx, w.Ref.Run, w.Ref.Lease, rundomain.Completed())); err != nil {
			t.Fatal(err)
		}
		release(t, sr.fx, w.Ref.Lease)
		origRun, err := sr.Runs.Last(ctx, w.Branch)
		if err != nil || origRun == nil {
			t.Fatalf("Runs.Last(legacy) = %+v, %v", origRun, err)
		}
		view, err := sr.configs.GetSelection(ctx, owner, w.Branch)
		if err != nil || view.From != runapp.SelectionFromLegacy || view.Selection != nil || view.Version != 0 {
			t.Fatalf("GetSelection(legacy) = %+v, %v; want from=legacy version=0 nil selection", view, err)
		}
		sr.notice(t, w.Branch, "n-legacy")
		if err := sr.wakes.WakeOnFacts(ctx, runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: w.Branch}, "w-legacy"); err != nil {
			t.Fatal(err)
		}
		wakeRun, _ := sr.decodeLast(t, w.Branch)
		if wakeRun.ID == w.Ref.Run || !bytes.Equal(wakeRun.Config.Body, origRun.Config.Body) {
			t.Fatalf("legacy wake did not reuse last.Config verbatim: got %q, want %q", wakeRun.Config.Body, origRun.Config.Body)
		}
	})
}

func executionBatchOff() executiondata.BatchOptions { return executiondata.BatchOptions{} }
