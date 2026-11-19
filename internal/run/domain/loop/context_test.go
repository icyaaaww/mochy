package loop

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Path builders for the normaliser: ids are their own text.
func pUser(text string) PlanNode {
	return PlanNode{ID: kernel.NodeID(text), Role: wire.RoleUser, HasText: true}
}

func pHidden(text string, run kernel.RunID) PlanNode {
	return PlanNode{ID: kernel.NodeID(text), Role: wire.RoleInjection, Run: run, HasText: true}
}

func pText(text string) PlanNode {
	return PlanNode{ID: kernel.NodeID(text), Role: wire.RoleAssistant, HasText: strings.TrimSpace(text) != ""}
}

func pCalls(text string, ids ...string) PlanNode {
	n := pText(text)
	n.ID = kernel.NodeID("calls:" + text + strings.Join(ids, ","))
	n.Calls = ids
	return n
}

func pResult(id string) PlanNode {
	return PlanNode{ID: kernel.NodeID("result " + id), Role: wire.RoleTool, Answers: id}
}

func pCut(n PlanNode) PlanNode {
	n.Incomplete = true
	return n
}

// shape renders a request as tokens: role:id, text:id for a text-only
// entry, aborted(call) for a stand-in result.
func shape(path []PlanNode, ss []Shown) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		n := path[s.Index]
		switch s.Kind {
		case ShowText:
			out[i] = "text:" + string(n.ID)
		case ShowAborted:
			out[i] = "aborted(" + n.Calls[s.Call] + ")"
		default:
			out[i] = string(n.Role) + ":" + string(n.ID)
		}
	}
	return out
}

func body(path []PlanNode) []string {
	return shape(path, PlanModel(path, nil, "r").Body)
}

func check(t *testing.T, path []PlanNode, want ...string) {
	t.Helper()
	if got := body(path); !slices.Equal(got, want) {
		t.Fatalf("request =\n  %v\nwant\n  %v", got, want)
	}
}

// Ports of internal/biz/context_normalize_test.go.
func TestNormaliseCompleteHistoryUnchanged(t *testing.T) {
	path := []PlanNode{pUser("q"), pCalls("", "a", "b"), pResult("a"), pResult("b"), pText("done"), pUser("q2"), pText("a2")}
	var want []string
	for _, n := range path {
		want = append(want, string(n.Role)+":"+string(n.ID))
	}
	check(t, path, want...)
}

func TestNormaliseIncompleteBeforeUserKeepsOnlyText(t *testing.T) {
	cut := pCut(pCalls("partial answer", "a", "b"))
	check(t, []PlanNode{pUser("q"), cut, pUser("go on")}, "user:q", "text:"+string(cut.ID), "user:go on")
}

func TestNormaliseIncompleteBeforeUserWithoutTextDropped(t *testing.T) {
	for name, cut := range map[string]PlanNode{
		"calls only":      pCut(pCalls("", "a")),
		"reasoning only":  pCut(pText("")),
		"whitespace text": pCut(pCalls(" \n", "a")),
	} {
		t.Run(name, func(t *testing.T) {
			check(t, []PlanNode{pUser("q"), cut, pUser("again")}, "user:q", "user:again")
		})
	}
}

func TestNormaliseTrailingIncompleteDropped(t *testing.T) {
	a := pCalls("", "a")
	check(t, []PlanNode{pUser("q"), a, pResult("a"), pCut(pCalls("half", "b"))}, "user:q", "assistant:"+string(a.ID), "tool:result a")
}

func TestNormaliseIncompleteRegeneratedByContinueDropped(t *testing.T) {
	check(t, []PlanNode{pUser("u1"), pCut(pText("half")), pText("full answer"), pUser("u2")}, "user:u1", "assistant:full answer", "user:u2")
	b := pCalls("", "b")
	check(t, []PlanNode{pUser("u1"), pCut(pCalls("half", "a")), b, pResult("b"), pText("done"), pUser("u2")},
		"user:u1", "assistant:"+string(b.ID), "tool:result b", "assistant:done", "user:u2")
}

// An injection of another run never shows; one between the partial and
// the reply does not hide the reply.
func TestNormaliseUserReplyAfterHiddenTurnKeepsText(t *testing.T) {
	check(t, []PlanNode{pUser("q"), pCut(pText("half")), pHidden("reminder", "r0"), pUser("go on")}, "user:q", "text:half", "user:go on")
}

func TestNormaliseHiddenTurnIsNotAUserReply(t *testing.T) {
	path := []PlanNode{pUser("q"), pCut(pText("half")), pHidden("reminder", "r")}
	m := PlanModel(path, nil, "r")
	if got := shape(path, m.Body); !slices.Equal(got, []string{"user:q"}) {
		t.Fatalf("body %v", got)
	}
	if got := shape(path, m.Lead); !slices.Equal(got, []string{"injection:reminder"}) {
		t.Fatalf("lead %v", got)
	}
}

func TestNormaliseSynthesizesMissingResults(t *testing.T) {
	ab, a, b := pCalls("", "a", "b"), pCalls("", "a"), pCalls("", "b")
	check(t, []PlanNode{pUser("q"), ab, pResult("a")}, "user:q", "assistant:"+string(ab.ID), "tool:result a", "aborted(b)")
	check(t, []PlanNode{pUser("q"), a, pUser("still there?"), pText("yes")},
		"user:q", "assistant:"+string(a.ID), "aborted(a)", "user:still there?", "assistant:yes")
	check(t, []PlanNode{pUser("q"), a, b, pResult("b")},
		"user:q", "assistant:"+string(a.ID), "aborted(a)", "assistant:"+string(b.ID), "tool:result b")
}

func TestNormaliseResultsInCallOrder(t *testing.T) {
	abc := pCalls("", "a", "b", "c")
	check(t, []PlanNode{pUser("q"), abc, pResult("c"), pResult("a"), pResult("b"), pUser("next")},
		"user:q", "assistant:"+string(abc.ID), "tool:result a", "tool:result b", "tool:result c", "user:next")
	check(t, []PlanNode{pUser("q"), abc, pResult("c"), pResult("a")},
		"user:q", "assistant:"+string(abc.ID), "tool:result a", "aborted(b)", "tool:result c")
	rr := pCalls("", "Read", "Read")
	r1, r2 := pResult("Read"), pResult("Read")
	r2.ID = "result Read 2"
	path := []PlanNode{pUser("q"), rr, r1, r2}
	check(t, path, "user:q", "assistant:"+string(rr.ID), "tool:result Read", "tool:result Read 2")
	live := []PlanNode{pUser("q"), pCalls("", "a", "b"), pResult("a"), pResult("b")}
	stored := []PlanNode{live[0], live[1], live[3], live[2]}
	if fmt.Sprint(body(live)) != fmt.Sprint(body(stored)) {
		t.Fatalf("rebuilt %v != live %v", body(stored), body(live))
	}
}

func TestNormaliseDropsOrphanResults(t *testing.T) {
	a := pCalls("", "a")
	dup := pResult("a")
	dup.ID = "dup"
	check(t, []PlanNode{pResult("x"), pUser("q"), a, pResult("a"), dup, pResult("z"), pUser("next"), pResult("a"),
		pCut(pCalls("", "c")), pResult("c")}, "user:q", "assistant:"+string(a.ID), "tool:result a", "user:next")
}

// Injections lead the requests of their own run only; a notice stays in
// place for every run.
func TestPlanModelLeadsWithOwnInjections(t *testing.T) {
	notice := pHidden("notice", "r0")
	notice.Notices = true
	path := []PlanNode{pUser("q"), pHidden("reminder r0", "r0"), notice, pText("a0"), pUser("again"), pHidden("reminder r1", "r1")}
	for run, want := range map[kernel.RunID][2][]string{
		"r1": {{"injection:reminder r1"}, {"user:q", "injection:notice", "assistant:a0", "user:again"}},
		"r0": {{"injection:reminder r0"}, {"user:q", "injection:notice", "assistant:a0", "user:again"}},
	} {
		m := PlanModel(path, nil, run)
		if got := shape(path, m.Lead); !slices.Equal(got, want[0]) {
			t.Fatalf("run %s lead %v, want %v", run, got, want[0])
		}
		if got := shape(path, m.Body); !slices.Equal(got, want[1]) {
			t.Fatalf("run %s body %v, want %v", run, got, want[1])
		}
	}
}
