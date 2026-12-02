package loop

import (
	"slices"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// A segment always covers the path from its start, so the summary stands
// first and nothing it does not cover can precede it.
func TestBuildPlan(t *testing.T) {
	path := withRefs([]PlanItem{
		{ID: "u1", Role: wire.RoleUser}, {ID: "a1", Role: wire.RoleAssistant}, {ID: "t1", Role: wire.RoleTool},
		{ID: "a2", Role: wire.RoleAssistant}, {ID: "u2", Role: wire.RoleUser}, {ID: "a3", Role: wire.RoleAssistant},
	})
	tests := []struct {
		name        string
		seg         *convdomain.SegmentView
		wantSeg     string
		wantVisible []int
	}{
		{"no segment shows all", nil, "", []int{0, 1, 2, 3, 4, 5}},
		{"segment hides the path through its end", &convdomain.SegmentView{ID: "s", UpTo: path[4].Ref}, "s", []int{5}},
		{"off path ignored", &convdomain.SegmentView{ID: "s", UpTo: wire.NodeRef{Branch: testBranch, Seq: 99}}, "", []int{0, 1, 2, 3, 4, 5}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := BuildPlan(path, tc.seg)
			got := ""
			if p.Segment != nil {
				got = p.Segment.ID
			}
			if got != tc.wantSeg || !slices.Equal(p.Visible, tc.wantVisible) {
				t.Fatalf("plan = seg %q visible %v, want %q %v", got, p.Visible, tc.wantSeg, tc.wantVisible)
			}
		})
	}
}
