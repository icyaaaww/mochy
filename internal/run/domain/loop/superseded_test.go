package loop

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestSupersededOutputIsDisplayOnly(t *testing.T) {
	abandoned := asst("abandoned", "r", "never-executed")
	abandoned.Incomplete, abandoned.Superseded = true, true
	v, err := Fold("r", []wire.Entry{user("u"), abandoned, asst("done", "r")})
	if err != nil || v.Committed != 1 || len(v.Open) != 0 || v.CutRun != "" || v.LastNode != "done" {
		t.Fatalf("fold = %+v, %v", v, err)
	}
	path := []PlanNode{
		{ID: "u", Role: wire.RoleUser},
		{ID: "done", Role: wire.RoleAssistant, HasText: true},
		{ID: "abandoned", Role: wire.RoleAssistant, Superseded: true, Incomplete: true, HasText: true, Calls: []string{"never-executed"}},
		{ID: "next", Role: wire.RoleUser},
	}
	p := BuildPlan(path, nil)
	if !slices.Equal(p.Visible, []int{0, 1, 3}) {
		t.Fatal(p.Visible)
	}
	if got := PrevCut(path, -1, len(path)); got != 1 {
		t.Fatalf("compaction cut = %d", got)
	}
	m := PlanModel(path, nil, "next-run")
	if len(m.Body) != 3 {
		t.Fatalf("model context = %+v", m)
	}
}
