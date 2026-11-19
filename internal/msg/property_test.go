package msg

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
)

// producible lists the wire nodes history can hold: every node a writer
// stores through ToWire, and the result nodes conversation writes itself
// when it settles calls (one node per call, any status).
func producible(t *testing.T) []wire.Node {
	t.Helper()
	r := newRegistry(t)
	var out []wire.Node
	for _, c := range roundTrips {
		w, err := ToWire(r, c.n)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		out = append(out, w)
	}
	settled := func(id kernel.NodeID, call string, s wire.ToolStatus) wire.Node {
		return wire.Node{ID: id, Role: wire.RoleTool, Origin: wire.Origin{Run: "r"},
			Parts: wire.Parts{wire.ToolResult{CallID: call, Name: "Bash", Status: s}}}
	}
	// Three calls closed together: three nodes, one result each.
	out = append(out,
		settled("end-r-1", "c1", wire.ToolInterrupted), settled("end-r-2", "c2", wire.ToolCancelled),
		settled("end-r", "c3", wire.ToolInterrupted),
		wire.Node{ID: "t9", Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "c9", Name: "Read",
			Status: wire.ToolError, Content: "no such file", File: &tool.FileState{Path: "/a"}}}},
		wire.Node{ID: "t8", Role: wire.RoleTool, Parts: wire.Parts{
			wire.ToolResult{CallID: "c8", Name: "Read", Status: wire.ToolOK, Content: "see"},
			wire.Image{Key: "o/shot", Mime: "image/png"}, wire.Text{Text: "caption"}}},
		wire.Node{ID: "i2", Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "changed"}},
			Notices: []tool.FileNotice{{Path: "/a"}}},
	)
	return out
}

// TestWireRoundTrip: for every node history can hold, ToWire(FromWire(n))
// is n, also after the stored bytes.
func TestWireRoundTrip(t *testing.T) {
	r := newRegistry(t)
	for _, n := range producible(t) {
		t.Run(string(n.ID), func(t *testing.T) {
			raw, err := wire.Encode(n)
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			var stored wire.RawEntry
			if err := json.Unmarshal(b, &stored); err != nil {
				t.Fatal(err)
			}
			e, err := wire.Upcast(stored)
			if err != nil {
				t.Fatal(err)
			}
			for _, in := range []wire.Node{n, e.(wire.Node)} {
				m, err := FromWire(r, in)
				if err != nil {
					t.Fatalf("FromWire: %v", err)
				}
				back, err := ToWire(r, m)
				if err != nil {
					t.Fatalf("ToWire: %v", err)
				}
				if !reflect.DeepEqual(back, n) {
					t.Fatalf("ToWire(FromWire(n)) =\n%#v\nwant\n%#v", back, n)
				}
			}
		})
	}
}
