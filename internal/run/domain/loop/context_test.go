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
	return shape(path, PlanModel(path, nil, -1).Body)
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
	m := PlanModel(path, nil, -1)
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
	m := PlanModel(path, nil, -1)
	if got := shape(path, m.Body); !slices.Equal(got, want) {
		t.Fatalf("body = %v, want %v", got, want)
	}
}

// Body leaves out every epoch and every delta before the current epoch,
// native or older node alike: the snapshot shows the context state once.
// A delta after the current epoch stays in place, and so does an injection
// without a payload, such as a hidden message migrated from the old
// backend.
func TestPlanModelDropsEpochsAndEarlierDeltas(t *testing.T) {
	ctx := func(id string, k EntryKind) PlanItem {
		return PlanItem{ID: kernel.NodeID(id), Role: wire.RoleInjection, Kind: k, HasText: true}
	}
	path := withRefs([]PlanItem{
		pUser("q"), ctx("e1", EntryEpoch), pText("a0"),
		pUser("next"), ctx("d1", EntryDelta), pHidden("migrated profile"), pText("a1"),
		pUser("more"), ctx("e2", EntryEpoch), ctx("d2", EntryDelta), pText("a2"),
	})
	if got := CurrentEpoch(path); got != 8 {
		t.Fatalf("CurrentEpoch = %d, want 8", got)
	}
	for _, tc := range []struct {
		name  string
		path  []PlanItem
		epoch int
		want  []string
	}{
		{"current epoch on path", path, 8,
			[]string{"user:q", "assistant:a0", "user:next", "injection:migrated profile", "assistant:a1", "user:more", "injection:d2", "assistant:a2"}},
		{"first epoch current", path, 1,
			[]string{"user:q", "assistant:a0", "user:next", "injection:d1", "injection:migrated profile", "assistant:a1", "user:more", "injection:d2", "assistant:a2"}},
		{"current epoch past a cut path", path[:7], 8,
			[]string{"user:q", "assistant:a0", "user:next", "injection:migrated profile", "assistant:a1"}},
		{"no epoch", path, -1,
			[]string{"user:q", "assistant:a0", "user:next", "injection:d1", "injection:migrated profile", "assistant:a1", "user:more", "injection:d2", "assistant:a2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shape(tc.path, PlanModel(tc.path, nil, tc.epoch).Body); !slices.Equal(got, tc.want) {
				t.Fatalf("body = %v, want %v", got, tc.want)
			}
		})
	}
}

// The current epoch is the last one not superseded, the one FoldContext
// folds.
func TestCurrentEpochSkipsSuperseded(t *testing.T) {
	e1 := PlanItem{ID: "e1", Role: wire.RoleInjection, Kind: EntryEpoch}
	e2 := e1
	e2.ID, e2.Superseded = "e2", true
	if got := CurrentEpoch([]PlanItem{pUser("q"), e1, e2}); got != 1 {
		t.Fatalf("CurrentEpoch = %d, want 1", got)
	}
	if got := CurrentEpoch([]PlanItem{pUser("q")}); got != -1 {
		t.Fatalf("CurrentEpoch without epoch = %d, want -1", got)
	}
}
