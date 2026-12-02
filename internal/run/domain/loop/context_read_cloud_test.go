package loop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// readsSpace reports whether text tells the model the file tools take
// space:/.
func readsSpace(text string) bool {
	return strings.Contains(text, "take a space:/ reference")
}

// An agent keeps Read for attachments when its file tools go off; its Read
// then cannot reach the cloud space. On the same branch, turning the file
// tools off says nothing about space:/, and turning them on again gives the
// space:/ guidance again, once.
func TestReadCloudHintFollowsFileTools(t *testing.T) {
	readSnap := snapOf("Read", "Read files", `{"type":"object"}`, 1)
	delSnap := snapOf("delete_object", "Delete cloud object", `{"type":"object"}`, 1)
	snaps := map[string]wire.ToolSnapshot{}
	cloud := wire.EnvState{CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: "space-A"}}
	es := timeline(wUser("u1", "draw"))
	turn := func(off bool) ReconcileResult {
		t.Helper()
		res := reconcile(ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{readSnap, delSnap},
			Instructions: "sys", Env: cloud, ReadCloudOff: off})
		es = commitReconcile(t, es, snaps, res)
		return res
	}

	if r := turn(false); r.Kind != ReconcileEpoch || !readsSpace(wire.ContextText(r.Entry)) {
		t.Fatalf("epoch with the file tools = %q, want the space:/ guidance", wire.ContextText(r.Entry))
	}
	off := turn(true)
	offDelta, ok := wire.ContextDeltaOf(off.Entry)
	if off.Kind != ReconcileDelta || !ok || readsSpace(wire.ContextText(off.Entry)) || offDelta.CloudSpace == nil || !offDelta.CloudSpace.ReadCloudOff {
		t.Fatalf("file tools off = %+v %q, want a silent record that Read cannot reach the space", offDelta, wire.ContextText(off.Entry))
	}
	if r := turn(true); r.Kind != ReconcileNoop {
		t.Fatalf("file tools still off = %+v, want Noop", r)
	}
	on := turn(false)
	if on.Kind != ReconcileDelta || !readsSpace(wire.ContextText(on.Entry)) {
		t.Fatalf("file tools on again = %q, want the space:/ guidance again", wire.ContextText(on.Entry))
	}
	if strings.Contains(wire.ContextText(on.Entry), "now available") || strings.Contains(wire.ContextText(on.Entry), "available again") {
		t.Fatalf("file tools on again = %q, the space itself never went away", wire.ContextText(on.Entry))
	}
	if r := turn(false); r.Kind != ReconcileNoop {
		t.Fatalf("steady turn = %+v, want Noop", r)
	}
}

// An epoch opened while Read could not reach the space never gave the
// guidance, so turning the file tools on gives it; the stored state says
// so, and a state stored before the flag existed reads as Read reaching
// the space.
func TestReadCloudHintFromEpochWithoutFileTools(t *testing.T) {
	readSnap := snapOf("Read", "Read files", `{"type":"object"}`, 1)
	snaps := map[string]wire.ToolSnapshot{}
	cloud := wire.EnvState{CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: "space-A"}}
	es := timeline(wUser("u1", "look"))
	ep := reconcile(ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{readSnap},
		Instructions: "sys", Env: cloud, ReadCloudOff: true})
	gotEp, ok := wire.ContextEpochOf(ep.Entry)
	if ep.Kind != ReconcileEpoch || !ok || readsSpace(wire.ContextText(ep.Entry)) || !gotEp.Env.CloudSpace.ReadCloudOff {
		t.Fatalf("epoch without the file tools = %+v %q, want no space:/ guidance and the state recorded", gotEp.Env, wire.ContextText(ep.Entry))
	}
	b, err := json.Marshal(gotEp.Env.CloudSpace)
	if err != nil || !strings.Contains(string(b), `"read_cloud_off":true`) {
		t.Fatalf("stored state = %s, %v", b, err)
	}
	es = commitReconcile(t, es, snaps, ep)
	on := reconcile(ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{readSnap},
		Instructions: "sys", Env: cloud})
	if on.Kind != ReconcileDelta || !readsSpace(wire.ContextText(on.Entry)) {
		t.Fatalf("file tools on = %+v %q, want the space:/ guidance", on, wire.ContextText(on.Entry))
	}

	var old wire.CloudSpaceState
	if err := json.Unmarshal([]byte(`{"available":true,"space_id":"space-A","last_space_id":"space-A"}`), &old); err != nil {
		t.Fatal(err)
	}
	legacy := gotEp
	legacy.Env.CloudSpace = old
	legacyEs := timeline(wUser("u1", "look"), wire.Node{ID: "e_old", Role: wire.RoleInjection, ContextEpoch: &legacy})
	if !FoldContext(legacyEs).ReadCloudHinted {
		t.Fatal("an epoch stored before the flag existed must read as having given the guidance")
	}
	if r := reconcile(ReconcileInput{Entries: legacyEs, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{readSnap},
		Instructions: "sys", Env: cloud}); r.Kind != ReconcileNoop {
		t.Fatalf("legacy epoch, same tools = %+v, want Noop", r)
	}
}
