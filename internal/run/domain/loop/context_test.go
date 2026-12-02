package loop

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Path builders for the normaliser: ids are their own text.
func pUser(text string) PlanItem {
	return PlanItem{ID: kernel.NodeID(text), Role: wire.RoleUser, HasText: true}
}

func pHidden(text string) PlanItem {
	return PlanItem{ID: kernel.NodeID(text), Role: wire.RoleInjection, HasText: true}
}

func pText(text string) PlanItem {
	return PlanItem{ID: kernel.NodeID(text), Role: wire.RoleAssistant, HasText: strings.TrimSpace(text) != ""}
}

func pCalls(text string, ids ...string) PlanItem {
	n := pText(text)
	n.ID = kernel.NodeID("calls:" + text + strings.Join(ids, ","))
	n.Calls = ids
	return n
}

func pResult(id string) PlanItem {
	return PlanItem{ID: kernel.NodeID("result " + id), Role: wire.RoleTool, Answers: id}
}

func pCut(n PlanItem) PlanItem {
	n.Incomplete = true
	return n
}

// shape renders a request as tokens: role:id, text:id for a text-only
// entry, aborted(call) for a stand-in result.
func shape(path []PlanItem, ss []Shown) []string {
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

func body(path []PlanItem) []string {
	return shape(path, PlanModel(path, nil).Body)
}

func check(t *testing.T, path []PlanItem, want ...string) {
	t.Helper()
	if got := body(path); !slices.Equal(got, want) {
		t.Fatalf("request =\n  %v\nwant\n  %v", got, want)
	}
}

// Ports of internal/biz/context_normalize_test.go.
func TestNormaliseCompleteHistoryUnchanged(t *testing.T) {
	path := []PlanItem{pUser("q"), pCalls("", "a", "b"), pResult("a"), pResult("b"), pText("done"), pUser("q2"), pText("a2")}
	var want []string
	for _, n := range path {
		want = append(want, string(n.Role)+":"+string(n.ID))
	}
	check(t, path, want...)
}

func TestNormaliseIncompleteBeforeUserKeepsOnlyText(t *testing.T) {
	cut := pCut(pCalls("partial answer", "a", "b"))
	check(t, []PlanItem{pUser("q"), cut, pUser("go on")}, "user:q", "text:"+string(cut.ID), "user:go on")
}

func TestNormaliseIncompleteBeforeUserWithoutTextDropped(t *testing.T) {
	for name, cut := range map[string]PlanItem{
		"calls only":      pCut(pCalls("", "a")),
		"reasoning only":  pCut(pText("")),
		"whitespace text": pCut(pCalls(" \n", "a")),
	} {
		t.Run(name, func(t *testing.T) {
			check(t, []PlanItem{pUser("q"), cut, pUser("again")}, "user:q", "user:again")
		})
	}
}

func TestNormaliseTrailingIncompleteDropped(t *testing.T) {
	a := pCalls("", "a")
	check(t, []PlanItem{pUser("q"), a, pResult("a"), pCut(pCalls("half", "b"))}, "user:q", "assistant:"+string(a.ID), "tool:result a")
}

func TestNormaliseIncompleteRegeneratedByContinueDropped(t *testing.T) {
	check(t, []PlanItem{pUser("u1"), pCut(pText("half")), pText("full answer"), pUser("u2")}, "user:u1", "assistant:full answer", "user:u2")
	b := pCalls("", "b")
	check(t, []PlanItem{pUser("u1"), pCut(pCalls("half", "a")), b, pResult("b"), pText("done"), pUser("u2")},
		"user:u1", "assistant:"+string(b.ID), "tool:result b", "assistant:done", "user:u2")
}

// Every non-empty injection stays in place in Body across runs, and an
// injection between an incomplete reply and a user reply does not hide the
// user reply.
func TestNormaliseUserReplyAfterHiddenTurnKeepsText(t *testing.T) {
	check(t, []PlanItem{pUser("q"), pCut(pText("half")), pHidden("reminder"), pUser("go on")},
		"user:q", "text:half", "injection:reminder", "user:go on")
}

func TestNormaliseHiddenTurnIsNotAUserReply(t *testing.T) {
	path := []PlanItem{pUser("q"), pCut(pText("half")), pHidden("reminder")}
	m := PlanModel(path, nil)
	if got := shape(path, m.Body); !slices.Equal(got, []string{"user:q", "injection:reminder"}) {
		t.Fatalf("body %v", got)
	}
}

func TestNormaliseSynthesizesMissingResults(t *testing.T) {
	ab, a, b := pCalls("", "a", "b"), pCalls("", "a"), pCalls("", "b")
	check(t, []PlanItem{pUser("q"), ab, pResult("a")}, "user:q", "assistant:"+string(ab.ID), "tool:result a", "aborted(b)")
	check(t, []PlanItem{pUser("q"), a, pUser("still there?"), pText("yes")},
		"user:q", "assistant:"+string(a.ID), "aborted(a)", "user:still there?", "assistant:yes")
	check(t, []PlanItem{pUser("q"), a, b, pResult("b")},
		"user:q", "assistant:"+string(a.ID), "aborted(a)", "assistant:"+string(b.ID), "tool:result b")
}

func TestNormaliseResultsInCallOrder(t *testing.T) {
	abc := pCalls("", "a", "b", "c")
	check(t, []PlanItem{pUser("q"), abc, pResult("c"), pResult("a"), pResult("b"), pUser("next")},
		"user:q", "assistant:"+string(abc.ID), "tool:result a", "tool:result b", "tool:result c", "user:next")
	check(t, []PlanItem{pUser("q"), abc, pResult("c"), pResult("a")},
		"user:q", "assistant:"+string(abc.ID), "tool:result a", "aborted(b)", "tool:result c")
	rr := pCalls("", "Read", "Read")
	r1, r2 := pResult("Read"), pResult("Read")
	r2.ID = "result Read 2"
	path := []PlanItem{pUser("q"), rr, r1, r2}
	check(t, path, "user:q", "assistant:"+string(rr.ID), "tool:result Read", "tool:result Read 2")
	live := []PlanItem{pUser("q"), pCalls("", "a", "b"), pResult("a"), pResult("b")}
	stored := []PlanItem{live[0], live[1], live[3], live[2]}
	if fmt.Sprint(body(live)) != fmt.Sprint(body(stored)) {
		t.Fatalf("rebuilt %v != live %v", body(stored), body(live))
	}
}

func TestNormaliseDropsOrphanResults(t *testing.T) {
	a := pCalls("", "a")
	dup := pResult("a")
	dup.ID = "dup"
	check(t, []PlanItem{pResult("x"), pUser("q"), a, pResult("a"), dup, pResult("z"), pUser("next"), pResult("a"),
		pCut(pCalls("", "c")), pResult("c")}, "user:q", "assistant:"+string(a.ID), "tool:result a", "user:next")
}

// Every non-empty injection stays in place in Body regardless of which run
// wrote it; empty metadata-only injections are skipped.
func TestPlanModelKeepsInjectionsInPlaceAndSkipsEmpty(t *testing.T) {
	notice := pHidden("notice")
	emptyEpoch := PlanItem{ID: "e0", Role: wire.RoleInjection, EmptyInjection: true}
	emptyDelta := PlanItem{ID: "d1", Role: wire.RoleInjection, EmptyInjection: true}
	path := []PlanItem{
		pUser("q"),
		emptyEpoch,
		pHidden("reminder r0"),
		notice,
		pText("a0"),
		pUser("again"),
		emptyDelta,
		pHidden("reminder r1"),
	}
	want := []string{"user:q", "injection:reminder r0", "injection:notice", "assistant:a0", "user:again", "injection:reminder r1"}
	m := PlanModel(path, nil)
	if got := shape(path, m.Body); !slices.Equal(got, want) {
		t.Fatalf("body = %v, want %v", got, want)
	}
}

// An epoch bound to a compaction segment shows only while that segment is the
// one in effect; an epoch bound to no segment always shows.
func TestPlanModelShowsEpochOnlyUnderItsSegment(t *testing.T) {
	epoch := func(id, seg string) PlanItem {
		return PlanItem{ID: kernel.NodeID(id), Role: wire.RoleInjection, HasText: true, EpochSegment: seg}
	}
	path := withRefs([]PlanItem{
		epoch("e1", ""), pUser("q"), pText("a0"),
		epoch("e2", "s1"), pUser("next"), pText("a1"),
		epoch("e3", ""), pUser("more"),
	})
	for _, tc := range []struct {
		name string
		seg  *convdomain.SegmentView
		want []string
	}{
		{"no segment in effect", nil,
			[]string{"injection:e1", "user:q", "assistant:a0", "user:next", "assistant:a1", "injection:e3", "user:more"}},
		{"its own segment in effect", &convdomain.SegmentView{ID: "s1", UpTo: path[2].Ref},
			[]string{"injection:e2", "user:next", "assistant:a1", "injection:e3", "user:more"}},
		{"another segment in effect", &convdomain.SegmentView{ID: "s2", UpTo: path[2].Ref},
			[]string{"user:next", "assistant:a1", "injection:e3", "user:more"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shape(path, PlanModel(path, tc.seg).Body); !slices.Equal(got, tc.want) {
				t.Fatalf("body = %v, want %v", got, tc.want)
			}
		})
	}
}
