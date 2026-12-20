package loop

import (
	"strings"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

func TestExecEnvReconcileFoldAndRender(t *testing.T) {
	execTool := snapOf("exec_command", "Run shell command", `{"type":"object"}`, 1)
	readTool := snapOf("Read", "Read file", `{"type":"object"}`, 1)
	writeTool := snapOf("Write", "Write file", `{"type":"object"}`, 1)
	tools := []wire.ToolSnapshot{execTool, readTool, writeTool}
	snaps := map[string]wire.ToolSnapshot{}
	nodes := timeline(wUser("u1", "hello"))

	baseEnv := wire.EnvState{
		CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: "sp-1"},
		ExecEnv: &wire.ExecEnvState{
			FocusKind: "persistent_workspace",
			FocusID:   "w-1",
			FocusName: "工作区",
			EnvLocked: false,
			Mounted: []wire.MountedEnv{
				{Kind: "user_machine", ID: "m-1", Name: "MacBook"},
				{Kind: "persistent_workspace", ID: "w-1", Name: "工作区"},
			},
		},
	}

	// Opening an epoch freezes canonicalized ExecEnv (sorted by Kind, ID) and renders full guidance.
	res := reconcile(ReconcileInput{
		Entries:      nodes,
		Snapshots:    snaps,
		DesiredTools: tools,
		Mode:         "agent",
		Env:          baseEnv,
	})
	if res.Kind != ReconcileEpoch {
		t.Fatalf("first reconcile = %v, want ReconcileEpoch", res.Kind)
	}
	ep := epochOf(t, res)
	if ep.Env.ExecEnv == nil || len(ep.Env.ExecEnv.Mounted) != 2 {
		t.Fatalf("epoch ExecEnv = %+v", ep.Env.ExecEnv)
	}
	if ep.Env.ExecEnv.Mounted[0].Kind != "persistent_workspace" || ep.Env.ExecEnv.Mounted[1].Kind != "user_machine" {
		t.Fatalf("epoch Mounted not canonicalized: %+v", ep.Env.ExecEnv.Mounted)
	}
	epochText := wire.ContextText(res.Entry)
	space := strings.Index(epochText, "space:/.agents/")
	guide := strings.Index(epochText, "Execution environment types:")
	target := strings.Index(epochText, "Execution environment:")
	if space < 0 || guide <= space || target <= guide {
		t.Errorf("want File Space, then types, then execution target:\n%s", epochText)
	}
	for _, want := range []string{
		"user_machine",
		"workspace:",
		"sandbox:",
		"Current execution target: w-1 (工作区)\n  Type: workspace",
		"Other environments already approved for this session (no new user approval needed): MacBook (user_machine, ID: m-1)",
		"Documents/",
		"Pictures/",
		"Projects/",
		"Downloads/",
		"Uploads/",
		"space:/.agents/",
	} {
		if !strings.Contains(epochText, want) {
			t.Errorf("epoch rendered text missing %q:\n%s", want, epochText)
		}
	}
	nodes = commitReconcile(t, nodes, snaps, res)

	// Reconciling again with differently ordered Mounted slices is a pure Noop.
	reordered := wire.EnvState{
		CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: "sp-1"},
		ExecEnv: &wire.ExecEnvState{
			FocusKind: "persistent_workspace",
			FocusID:   "w-1",
			FocusName: "工作区",
			EnvLocked: false,
			Mounted: []wire.MountedEnv{
				{Kind: "persistent_workspace", ID: "w-1", Name: "工作区"},
				{Kind: "user_machine", ID: "m-1", Name: "MacBook"},
			},
		},
	}
	res2 := reconcile(ReconcileInput{
		Entries:      nodes,
		Snapshots:    snaps,
		DesiredTools: tools,
		Mode:         "agent",
		Env:          reordered,
	})
	if res2.Kind != ReconcileNoop {
		t.Fatalf("reordered Mounted reconcile = %v, want ReconcileNoop", res2.Kind)
	}

	// Changing ExecEnv ONLY (locking + switching focus) must produce a ReconcileDelta (not Noop, not Epoch).
	lockedEnv := wire.EnvState{
		CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: "sp-1"},
		ExecEnv: &wire.ExecEnvState{
			FocusKind: "ephemeral_sandbox",
			FocusID:   "w-2",
			FocusName: "Sandbox",
			EnvLocked: true,
			Mounted: []wire.MountedEnv{
				{Kind: "ephemeral_sandbox", ID: "w-2", Name: "Sandbox"},
			},
		},
	}
	res3 := reconcile(ReconcileInput{
		Entries:      nodes,
		Snapshots:    snaps,
		DesiredTools: tools,
		Mode:         "agent",
		Env:          lockedEnv,
	})
	if !strings.Contains(renderExecEnv(&wire.ExecEnvState{FocusKind: "persistent_workspace", FocusID: "w-1", FocusName: "工作区", Predicted: true}, nil, true), "Default execution target (predicted") {
		t.Fatal("predicted exec env should render as Default execution target")
	}
	if !strings.Contains(renderExecEnv(&wire.ExecEnvState{FocusKind: "persistent_workspace", FocusID: "w-1", FocusName: "工作区", Predicted: false}, nil, true), "Current execution target: w-1") {
		t.Fatal("attached exec env should render as Current execution target")
	}
	if res3.Kind != ReconcileDelta {
		t.Fatalf("env_locked change reconcile = %v, want ReconcileDelta", res3.Kind)
	}
	d := deltaOf(t, res3)
	if d.ExecEnv == nil || !d.ExecEnv.EnvLocked {
		t.Fatalf("delta ExecEnv = %+v, want EnvLocked=true", d.ExecEnv)
	}
	deltaText := wire.ContextText(res3.Entry)
	if !strings.Contains(deltaText, "LOCKED") || !strings.Contains(deltaText, "read-only") ||
		strings.Index(deltaText, "read-only") >= strings.Index(deltaText, "Execution environment updated:") {
		t.Errorf("delta text missing LOCKED / read-only note:\n%s", deltaText)
	}

	// Folding Epoch + Delta yields the updated ExecEnv cleanly.
	nodes = commitReconcile(t, nodes, snaps, res3)
	folded := FoldContext(nodes)
	if folded.ExecEnv == nil || !folded.ExecEnv.EnvLocked || folded.ExecEnv.FocusID != "w-2" {
		t.Fatalf("folded ExecEnv = %+v, want locked focus w-2", folded.ExecEnv)
	}

	// Without cloud space available, rendered ExecEnv guidance MUST NOT leak space:/ prose.
	localEnv := wire.EnvState{
		ExecEnv: baseEnv.ExecEnv.Clone(),
	}
	localRes := reconcile(ReconcileInput{
		Entries:      timeline(wUser("u1", "local")),
		Snapshots:    map[string]wire.ToolSnapshot{},
		DesiredTools: []wire.ToolSnapshot{execTool},
		Mode:         "agent",
		Env:          localEnv,
	})
	localText := wire.ContextText(localRes.Entry)
	if strings.Contains(localText, "space:/") {
		t.Errorf("local-only ExecEnv leaked space:/ guidance:\n%s", localText)
	}
}

func TestExecutionGuidanceFollowsStateChanges(t *testing.T) {
	desktop := &wire.ExecEnvState{FocusKind: "user_machine"}
	workspace := &wire.ExecEnvState{FocusKind: "persistent_workspace"}
	locked := &wire.ExecEnvState{FocusKind: "ephemeral_sandbox", EnvLocked: true}
	first := renderExecEnv(desktop, nil, true)
	change := renderExecEnv(workspace, desktop, false)
	if strings.Contains(first+change, "tmux") ||
		strings.Contains(first+change, "unlocked") || strings.Contains(change, "persistent_workspace") {
		t.Fatalf("unexpected guidance: %s / %s", first, change)
	}
	if got := renderDeltaText(wire.ContextDelta{ExecEnv: locked}, wire.CloudSpaceState{}, workspace, true, false, false, false); !strings.Contains(got, "LOCKED") || strings.Contains(got, "File Space") {
		t.Fatalf("locked without File Space: %s", got)
	}
	if got := renderExecEnv(workspace, locked, true); !strings.Contains(got, "unlocked") || !strings.Contains(got, "Execution environment types") {
		t.Fatalf("unlock on context rebuild: %s", got)
	}
	if got := renderExecEnv(workspace, locked, false); !strings.Contains(got, "unlocked") || !strings.Contains(got, "may now be available") {
		t.Fatalf("unlock: %s", got)
	}
}

func TestFileSpaceSwitchDoesNotRepeatInstructions(t *testing.T) {
	prev := wire.CloudSpaceState{Available: true, LastSpaceID: "A"}
	next := wire.CloudSpaceState{Available: true, SpaceID: "B"}
	if got := renderFileSpace(next, prev, true, true); !strings.Contains(got, "switched") || strings.Contains(got, "Documents/") {
		t.Fatalf("switch: %s", got)
	}
	prev.ReadCloudOff = true
	if got := renderFileSpace(next, prev, true, true); !strings.Contains(got, "switched") || !strings.Contains(got, "Documents/") {
		t.Fatalf("switch with newly enabled access: %s", got)
	}
}

func TestExecutionTargetCreationSurvivesContextReconcile(t *testing.T) {
	execTool := snapOf("exec_command", "Run shell command", `{"type":"object"}`, 1)
	in := ReconcileInput{
		Entries:      timeline(wUser("u1", "hi")),
		Snapshots:    map[string]wire.ToolSnapshot{},
		DesiredTools: []wire.ToolSnapshot{execTool},
		Env: wire.EnvState{ExecEnv: &wire.ExecEnvState{
			CreateKind: "persistent_workspace",
		}},
	}
	ep := reconcile(in)
	if got := wire.ContextText(ep.Entry); !strings.Contains(got, "Current execution target: A new workspace will be created on first use.") {
		t.Fatalf("first-use note missing from epoch:\n%s", got)
	}
	in.Entries = commitReconcile(t, in.Entries, in.Snapshots, ep)
	in.Env.ExecEnv = &wire.ExecEnvState{FocusKind: "persistent_workspace", FocusID: "w-main", FocusName: "Development", Image: "debian:12"}
	d := reconcile(in)
	const want = "Current execution target: w-main (Development)\n  Type: workspace\n  Image: debian:12"
	if got := wire.ContextText(d.Entry); d.Kind != ReconcileDelta || !strings.Contains(got, want) || strings.Contains(got, "created on first use") {
		t.Fatalf("target should change to the existing workspace:\n%s", got)
	}
}

func TestExecutionTargetDetailsRefreshWithoutSwitching(t *testing.T) {
	in := ReconcileInput{
		Entries:      timeline(wUser("u1", "hi")),
		Snapshots:    map[string]wire.ToolSnapshot{},
		DesiredTools: []wire.ToolSnapshot{snapOf("exec_command", "Run", `{"type":"object"}`, 1)},
		Env: wire.EnvState{ExecEnv: &wire.ExecEnvState{
			FocusID: "m-1", FocusKind: "user_machine", FocusName: "Build <Mac>",
			OS: "darwin", Arch: "arm64", Shell: "/bin/zsh", WorkDir: "/work/A  B",
		}},
	}
	ep := reconcile(in)
	const want = `Current execution target: m-1 (Build &lt;Mac&gt;)
  Type: user_machine
  OS: darwin
  Architecture: arm64
  Default shell: /bin/zsh
  Working directory: /work/A  B
- Other environments`
	if got := wire.ContextText(ep.Entry); !strings.Contains(got, want) {
		t.Fatalf("machine details:\n%s", got)
	}
	in.Entries = commitReconcile(t, in.Entries, in.Snapshots, ep)
	in.Env.ExecEnv.WorkDir = "/work/new"
	d := reconcile(in)
	if got := wire.ContextText(d.Entry); d.Kind != ReconcileDelta || !strings.Contains(got, "Working directory: /work/new") || strings.Contains(got, "Execution environment types:") {
		t.Fatalf("directory change: %v\n%s", d.Kind, got)
	}
	in.Entries = commitReconcile(t, in.Entries, in.Snapshots, d)
	if got := reconcile(in); got.Kind != ReconcileNoop {
		t.Fatalf("unchanged details repeated: %v", got.Kind)
	}
}

func TestFileSpaceRestoredDuringLock(t *testing.T) {
	prev := &wire.ExecEnvState{EnvLocked: true}
	d := wire.ContextDelta{CloudSpace: &wire.CloudSpaceState{Available: true, SpaceID: "A"}}
	got := renderDeltaText(d, wire.CloudSpaceState{}, prev, true, true, false, false)
	if !strings.Contains(got, "space:/") || !strings.Contains(got, "File Space is read-only.") {
		t.Fatalf("restored File Space missing lock restriction: %s", got)
	}
}

func TestLockedTweaksDoNotRepeatReadOnlyAndUnlockRestoresWritable(t *testing.T) {
	prevCS := wire.CloudSpaceState{Available: true, SpaceID: "sp-1"}
	locked1 := &wire.ExecEnvState{FocusKind: "ephemeral_sandbox", FocusID: "sb-1", WorkDir: "/a", EnvLocked: true}
	locked2 := &wire.ExecEnvState{FocusKind: "ephemeral_sandbox", FocusID: "sb-1", WorkDir: "/b", EnvLocked: true}
	unlocked := &wire.ExecEnvState{FocusKind: "ephemeral_sandbox", FocusID: "sb-1", WorkDir: "/b", EnvLocked: false}

	// While already locked, a WorkDir update must NOT repeat "File Space is read-only."
	stayLocked := renderDeltaText(wire.ContextDelta{ExecEnv: locked2}, prevCS, locked1, true, false, false, false)
	if strings.Contains(stayLocked, "File Space is read-only.") {
		t.Fatalf("already-locked tweak repeated read-only notice:\n%s", stayLocked)
	}
	if !strings.Contains(stayLocked, "Working directory: /b") {
		t.Fatalf("missing updated WorkDir:\n%s", stayLocked)
	}

	// Unlocking must announce both environment unlock and File Space writability.
	afterUnlock := renderDeltaText(wire.ContextDelta{ExecEnv: unlocked}, prevCS, locked2, true, false, false, false)
	if !strings.Contains(afterUnlock, "Environment unlocked.") || !strings.Contains(afterUnlock, "File Space is writable again.") {
		t.Fatalf("unlock delta missing writable/unlocked notices:\n%s", afterUnlock)
	}
}

func TestSuppressRedundantExecEnvDeltaProse(t *testing.T) {
	execTool := snapOf("exec_command", "Run", `{"type":"object"}`, 1)
	tools := []wire.ToolSnapshot{execTool}
	snaps := map[string]wire.ToolSnapshot{}
	nodes := timeline(wUser("u1", "start"))

	// 1. Predicted target attaching on first use suppresses duplicate prose while committing state.
	pred := &wire.ExecEnvState{FocusKind: "persistent_workspace", FocusID: "w-1", FocusName: "Dev", Predicted: true}
	ep := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: pred}})
	nodes = commitReconcile(t, nodes, snaps, ep)

	attached := &wire.ExecEnvState{
		FocusKind: "persistent_workspace", FocusID: "w-1", FocusName: "Dev", Predicted: false,
		Mounted: []wire.MountedEnv{{Kind: "persistent_workspace", ID: "w-1", Name: "Dev"}},
	}
	resPred := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: attached}})
	if resPred.Kind != ReconcileDelta || wire.ContextText(resPred.Entry) != "" {
		t.Fatalf("predicted->attached should commit silent delta: kind=%v text=%q", resPred.Kind, wire.ContextText(resPred.Entry))
	}
	nodes = commitReconcile(t, nodes, snaps, resPred)

	// 1b. Predicted target attaching WITH newly populated WorkDir must NOT swallow metadata.
	predWithMetaNodes := timeline(wUser("u1", "start"))
	predMetaSnaps := map[string]wire.ToolSnapshot{}
	epMeta := reconcile(ReconcileInput{Entries: predWithMetaNodes, Snapshots: predMetaSnaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: pred}})
	predWithMetaNodes = commitReconcile(t, predWithMetaNodes, predMetaSnaps, epMeta)
	attachedWithDir := &wire.ExecEnvState{
		FocusKind: "persistent_workspace", FocusID: "w-1", FocusName: "Dev", WorkDir: "/workspace", Predicted: false,
		Mounted: []wire.MountedEnv{{Kind: "persistent_workspace", ID: "w-1", Name: "Dev"}},
	}
	resMeta := reconcile(ReconcileInput{Entries: predWithMetaNodes, Snapshots: predMetaSnaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: attachedWithDir}})
	if resMeta.Kind != ReconcileDelta || !strings.Contains(wire.ContextText(resMeta.Entry), "Working directory: /workspace") {
		t.Fatalf("predicted->attached with new metadata must emit update: kind=%v text=%q", resMeta.Kind, wire.ContextText(resMeta.Entry))
	}

	// 2. Model calling Environment(switch) suppresses back-to-back duplicate delta prose.
	nodes = push(nodes, wire.Node{
		ID: "t1", Role: wire.RoleTool,
		Parts: wire.Parts{wire.ToolResult{CallID: "c1", Name: toolsdomain.ToolEnvironment, Status: wire.ToolOK, Content: `{"environment_id":"m-1","info":{"id":"m-1","type":"user_machine"}}`}},
	})
	switched := &wire.ExecEnvState{
		FocusKind: "user_machine", FocusID: "m-1", FocusName: "Mac",
		Mounted: []wire.MountedEnv{
			{Kind: "persistent_workspace", ID: "w-1", Name: "Dev"},
			{Kind: "user_machine", ID: "m-1", Name: "Mac"},
		},
	}
	resSwitch := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: switched}})
	if resSwitch.Kind != ReconcileDelta || wire.ContextText(resSwitch.Entry) != "" {
		t.Fatalf("Environment switch should commit silent delta: kind=%v text=%q", resSwitch.Kind, wire.ContextText(resSwitch.Entry))
	}
	nodes = commitReconcile(t, nodes, snaps, resSwitch)

	// 2b. Unrelated Read output containing `"environment_id":"..."` must NOT suppress an external switch.
	nodes = push(nodes, wire.Node{
		ID: "t1b", Role: wire.RoleTool,
		Parts: wire.Parts{wire.ToolResult{CallID: "c1b", Name: toolsdomain.ToolRead, Status: wire.ToolOK, Content: `{"environment_id":"w-1"}`}},
	})
	extBack := &wire.ExecEnvState{
		FocusKind: "persistent_workspace", FocusID: "w-1", FocusName: "Dev",
		Mounted: switched.Mounted,
	}
	resReadCollision := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: extBack}})
	if resReadCollision.Kind != ReconcileDelta || !strings.Contains(wire.ContextText(resReadCollision.Entry), "Execution environment updated:") {
		t.Fatalf("Read output colliding with environment_id must not suppress switch: kind=%v text=%q", resReadCollision.Kind, wire.ContextText(resReadCollision.Entry))
	}
	nodes = commitReconcile(t, nodes, snaps, resReadCollision)

	// 3. Auto-creating tool (noteCreated or created_env_id) suppresses duplicate delta prose.
	nodes = push(nodes, wire.Node{
		ID: "t2", Role: wire.RoleTool,
		Parts: wire.Parts{wire.ToolResult{CallID: "c2", Name: toolsdomain.ToolRead, Status: wire.ToolOK, Content: "ok\nEnvironment auto-created: sb-9 (workdir: /work)"}},
	})
	created := &wire.ExecEnvState{
		FocusKind: "ephemeral_sandbox", FocusID: "sb-9",
		Mounted: []wire.MountedEnv{
			{Kind: "ephemeral_sandbox", ID: "sb-9"},
			{Kind: "persistent_workspace", ID: "w-1", Name: "Dev"},
			{Kind: "user_machine", ID: "m-1", Name: "Mac"},
		},
	}
	resCreate := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: created}})
	if resCreate.Kind != ReconcileDelta || wire.ContextText(resCreate.Entry) != "" {
		t.Fatalf("auto-created tool should commit silent delta: kind=%v text=%q", resCreate.Kind, wire.ContextText(resCreate.Entry))
	}
	nodes = commitReconcile(t, nodes, snaps, resCreate)

	// 4. External user switch after a user turn STILL emits "Execution environment updated:".
	nodes = push(nodes, wUser("u2", "switched in UI"))
	extSwitch := &wire.ExecEnvState{
		FocusKind: "user_machine", FocusID: "m-1", FocusName: "Mac",
		Mounted: created.Mounted,
	}
	resExt := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: wire.EnvState{ExecEnv: extSwitch}})
	if resExt.Kind != ReconcileDelta || !strings.Contains(wire.ContextText(resExt.Entry), "Execution environment updated:") {
		t.Fatalf("external switch after user turn must emit prose: kind=%v text=%q", resExt.Kind, wire.ContextText(resExt.Entry))
	}
}

func TestPostCompactionEpochOverridesStaleLockSummary(t *testing.T) {
	execTool := snapOf("exec_command", "Run", `{"type":"object"}`, 1)
	readTool := snapOf("Read", "Read", `{"type":"object"}`, 1)
	tools := []wire.ToolSnapshot{execTool, readTool}
	snaps := map[string]wire.ToolSnapshot{}
	nodes := timeline(wUser("u1", "start"))

	// Turn 1: locked.
	lockedEnv := wire.EnvState{
		CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: "sp-1"},
		ExecEnv:    &wire.ExecEnvState{FocusKind: "ephemeral_sandbox", FocusID: "sb-1", EnvLocked: true},
	}
	ep1 := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: lockedEnv})
	nodes = commitReconcile(t, nodes, snaps, ep1)

	// Turn 2: unlocked via Delta (later swallowed by compaction).
	unlockedEnv := wire.EnvState{
		CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: "sp-1"},
		ExecEnv:    &wire.ExecEnvState{FocusKind: "ephemeral_sandbox", FocusID: "sb-1", EnvLocked: false},
	}
	dUnlock := reconcile(ReconcileInput{Entries: nodes, Snapshots: snaps, DesiredTools: tools, Env: unlockedEnv})
	nodes = commitReconcile(t, nodes, snaps, dUnlock)
	nodes = push(nodes, wUser("u2", "continue"))

	// Compaction summarizes everything through u2; new Epoch opens while unlocked.
	seg := &convdomain.SegmentView{ID: "seg-1", UpTo: nodes[len(nodes)-1].Ref}
	ep2 := reconcile(ReconcileInput{
		Entries: nodes, Segment: seg, Snapshots: snaps, DesiredTools: tools, Env: unlockedEnv,
	})
	if ep2.Kind != ReconcileEpoch {
		t.Fatalf("post-compaction reconcile = %v, want ReconcileEpoch", ep2.Kind)
	}
	txt := wire.ContextText(ep2.Entry)
	if !strings.Contains(txt, "Environment unlocked.") || !strings.Contains(txt, "File Space is writable again.") {
		t.Fatalf("post-compaction unlocked epoch must override stale lock/read-only summary:\n%s", txt)
	}
	nodes = commitReconcile(t, nodes, snaps, ep2)

	// A later non-compaction rebake under the SAME segment must NOT repeat the unlock notice.
	ep3 := reconcile(ReconcileInput{
		Entries: nodes, Segment: seg, Snapshots: snaps, DesiredTools: tools, Env: unlockedEnv,
		Policy: func(RebakeInput) (string, bool) { return "policy", true },
	})
	if ep3.Kind != ReconcileEpoch {
		t.Fatalf("policy rebake = %v, want ReconcileEpoch", ep3.Kind)
	}
	if txt3 := wire.ContextText(ep3.Entry); strings.Contains(txt3, "Environment unlocked.") || strings.Contains(txt3, "File Space is writable again.") {
		t.Fatalf("later rebake under same segment must not repeat unlock notice:\n%s", txt3)
	}

	// Non-compaction Epoch transitioning directly from locked -> unlocked emits both notices.
	directNodes := timeline(wUser("u1", "start"))
	directSnaps := map[string]wire.ToolSnapshot{}
	dEp1 := reconcile(ReconcileInput{Entries: directNodes, Snapshots: directSnaps, DesiredTools: tools, Env: lockedEnv})
	directNodes = commitReconcile(t, directNodes, directSnaps, dEp1)
	dEp2 := reconcile(ReconcileInput{
		Entries: directNodes, Snapshots: directSnaps, DesiredTools: tools, Env: unlockedEnv,
		Policy: func(RebakeInput) (string, bool) { return "policy", true },
	})
	if txtDirect := wire.ContextText(dEp2.Entry); !strings.Contains(txtDirect, "Environment unlocked.") || !strings.Contains(txtDirect, "File Space is writable again.") {
		t.Fatalf("non-compaction unlock epoch must emit both unlocked and writable notices:\n%s", txtDirect)
	}
}

func TestNoSandboxPrunesCloudEnvironmentGuide(t *testing.T) {
	got := renderExecEnv(&wire.ExecEnvState{FocusKind: "user_machine", FocusID: "m-1", NoSandbox: true}, nil, true)
	if !strings.Contains(got, "user_machine:") {
		t.Fatalf("no-sandbox guide missing user_machine:\n%s", got)
	}
	for _, forbidden := range []string{"workspace:", "sandbox:", "cloud environment"} {
		if strings.Contains(strings.ToLower(got), forbidden) {
			t.Fatalf("no-sandbox guide leaked %q:\n%s", forbidden, got)
		}
	}
}
