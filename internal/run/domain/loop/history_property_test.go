package loop

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// callIDs is the pool a generated round draws its call ids from: ids repeat
// within a round and across rounds, and one is empty, as a provider's can be.
var callIDs = []string{"a", "b", "Read", "", "c"}

func byteAt(raw []byte, i int) byte {
	if i < len(raw) {
		return raw[i]
	}
	return 0
}

// historyOf decodes raw into a branch path of the requesting run "r". The
// low three bits of a byte pick the node: a user turn, an injection of one
// run, a notice injection with or without a run, an assistant round (cut or
// whole, followed by two bytes that pick its calls and which of them get
// results), or a stray result. Other bits flag a node superseded, with
// text, or of another run. An assistant's results come in call order,
// reversed, short of the last call, or not at all, so about half of the
// paths are well formed.
func historyOf(raw []byte) ([]PlanItem, []kernel.RunID) {
	var path []PlanItem
	var runs []kernel.RunID
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		n := PlanItem{ID: kernel.NodeID(fmt.Sprintf("n%d", len(path))), Superseded: b>>3&7 == 0, HasText: b&0x40 != 0}
		run := kernel.RunID("r")
		if b&0x80 != 0 {
			run = "other"
		}
		var nodeRun kernel.RunID
		switch b & 7 {
		case 0, 1:
			n.Role = wire.RoleUser
		case 2:
			n.Role, nodeRun, n.EmptyInjection = wire.RoleInjection, run, b&0x40 == 0
		case 3:
			n.Role = wire.RoleInjection
		case 4:
			n.Role, nodeRun = wire.RoleInjection, run
		case 5, 6:
			n.Role, nodeRun, n.Incomplete = wire.RoleAssistant, run, b&7 == 6
			spec, ids := byteAt(raw, i+1), int(byteAt(raw, i+2))
			i += 2
			for range int(spec & 3) {
				n.Calls = append(n.Calls, callIDs[ids%len(callIDs)])
				ids /= len(callIDs)
			}
			path = append(path, n)
			runs = append(runs, nodeRun)
			for _, id := range answersTo(n.Calls, spec>>2&3) {
				path = append(path, PlanItem{ID: kernel.NodeID(fmt.Sprintf("n%d", len(path))), Role: wire.RoleTool, Answers: id, Superseded: n.Superseded})
				runs = append(runs, "")
			}
			continue
		default:
			n.Role, n.Answers = wire.RoleTool, callIDs[int(b>>5)%len(callIDs)]
		}
		path = append(path, n)
		runs = append(runs, nodeRun)
	}
	return path, runs
}

// answersTo is the call ids a generated round gets results for.
func answersTo(calls []string, mode byte) []string {
	out := slices.Clone(calls)
	switch mode {
	case 0:
		return nil
	case 2:
		slices.Reverse(out)
	case 3:
		return out[:max(0, len(out)-1)]
	}
	return out
}

// entriesOf is the committed form of path: one wire node per plan node.
func entriesOf(path []PlanItem, runs []kernel.RunID) []wire.Entry {
	out := make([]wire.Entry, len(path))
	for i, n := range path {
		var run kernel.RunID
		if i < len(runs) {
			run = runs[i]
		}
		w := wire.Node{ID: n.ID, Role: n.Role, Origin: wire.Origin{Run: run}, Incomplete: n.Incomplete, Superseded: n.Superseded}
		if n.HasText {
			w.Parts = append(w.Parts, wire.Text{Text: "t"})
		}
		for _, c := range n.Calls {
			w.Parts = append(w.Parts, wire.ToolCall{CallID: c, Name: "t", Args: "{}"})
		}
		if n.Role == wire.RoleTool {
			w.Parts = append(w.Parts, wire.ToolResult{CallID: n.Answers, Status: wire.ToolOK})
		}
		out[i] = w
	}
	return out
}

// skippedInjection is a metadata-only injection with empty Parts; it is
// omitted from the request body so no empty user message is emitted.
func skippedInjection(n PlanItem) bool {
	return n.Role == wire.RoleInjection && n.EmptyInjection
}

// userReplies reports whether the first node after from that is neither a
// result nor an injection is a user turn.
func userReplies(path []PlanItem, from int) bool {
	for _, n := range path[from+1:] {
		if n.Superseded || n.Role == wire.RoleTool || n.Role == wire.RoleInjection {
			continue
		}
		return n.Role == wire.RoleUser
	}
	return false
}

// seen counts what a history showed, so the run can tell it exercised the
// branches a property is about.
type seen struct{ wellFormed, texts, aborts int }

// checkHistory checks every property of the history raw decodes to.
func checkHistory(t *testing.T, raw []byte) seen {
	t.Helper()
	defer func() {
		if t.Failed() {
			t.Logf("history bytes %s", hex.EncodeToString(raw))
		}
	}()
	path, runs := historyOf(raw)
	var s seen
	s.texts, s.aborts = checkRequest(t, path)
	checkFold(t, path, runs)
	checkCurrentEpoch(t, path, runs)
	if !modelFold(path, runs, "r").malformed {
		s.wellFormed = 1
	}
	return s
}

// checkRequest checks the request over path: the nodes it lists in Body,
// every call answered once and in order, and a request that is its own fixed
// point and a valid history.
func checkRequest(t *testing.T, path []PlanItem) (texts, aborts int) {
	t.Helper()
	m := PlanModel(path, nil, -1)
	checkListed(t, path, m.Body)
	checkRounds(t, path, m.Body)
	checkReplanned(t, path, m.Body)
	for _, s := range m.Body {
		switch s.Kind {
		case ShowText:
			texts++
		case ShowAborted:
			aborts++
		}
	}
	return texts, aborts
}

// checkListed: apart from results and stand-ins, the body lists the live
// nodes in path order (skipping empty metadata-only injections). An
// incomplete assistant shows only its text, and only when a user turn
// answers it; any other incomplete one is gone.
func checkListed(t *testing.T, path []PlanItem, req []Shown) {
	t.Helper()
	var want, got []Shown
	for i, n := range path {
		switch {
		case n.Superseded, n.Role == wire.RoleTool, skippedInjection(n):
		case n.Role == wire.RoleAssistant && n.Incomplete:
			if n.HasText && userReplies(path, i) {
				want = append(want, Shown{Kind: ShowText, Index: i})
			}
		default:
			want = append(want, Shown{Kind: ShowNode, Index: i})
		}
	}
	for _, s := range req {
		if s.Kind != ShowAborted && path[s.Index].Role != wire.RoleTool {
			got = append(got, s)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("listed %+v, want %+v", got, want)
	}
}

// checkRounds: after a whole assistant node, the body holds one entry per
// call, in call order: the call's own result or a stand-in. A result shows
// at most once, only for a call it names, and only when nothing but results
// and skipped empty injections lie between it and its round.
func checkRounds(t *testing.T, path []PlanItem, req []Shown) {
	t.Helper()
	round, next := -1, 0
	var calls []string
	shown := map[int]bool{}
	for _, s := range req {
		n := path[s.Index]
		switch {
		case s.Kind == ShowAborted:
			if s.Index != round || s.Call != next {
				t.Fatalf("stand-in %+v where call %d of round %d is due", s, next, round)
			}
			next++
		case n.Role == wire.RoleTool:
			if shown[s.Index] || round < 0 || next >= len(calls) || n.Answers == "" || n.Answers != calls[next] {
				t.Fatalf("result %q (node %d) shown as call %d of round %d %v (twice: %v)", n.Answers, s.Index, next, round, calls, shown[s.Index])
			}
			for _, between := range path[round+1 : s.Index] {
				if !between.Superseded && between.Role != wire.RoleTool && !skippedInjection(between) {
					t.Fatalf("result at %d shown for round %d across node %s", s.Index, round, between.ID)
				}
			}
			shown[s.Index] = true
			next++
		default:
			if next != len(calls) {
				t.Fatalf("round %d left %d of %d calls without a result before node %d", round, len(calls)-next, len(calls), s.Index)
			}
			round, calls, next = -1, nil, 0
			if s.Kind == ShowNode && n.Role == wire.RoleAssistant {
				round, calls = s.Index, n.Calls
			}
		}
	}
	if next != len(calls) {
		t.Fatalf("the last round left %d of %d calls without a result", len(calls)-next, len(calls))
	}
}

// replanned is the path a request becomes once it is committed: each
// stand-in a result node, each shown text a whole assistant node.
func replanned(path []PlanItem, req []Shown) []PlanItem {
	out := make([]PlanItem, len(req))
	for i, s := range req {
		n := path[s.Index]
		switch s.Kind {
		case ShowText:
			n.Incomplete, n.Calls = false, nil
		case ShowAborted:
			n = PlanItem{ID: kernel.NodeID(fmt.Sprintf("%s#%d", n.ID, s.Call)), Role: wire.RoleTool, Answers: n.Calls[s.Call]}
		}
		out[i] = n
	}
	return out
}

// checkReplanned: planning a request again shows the same entries, and the
// request is a history the wire formats accept, with no call left open.
func checkReplanned(t *testing.T, path []PlanItem, req []Shown) {
	t.Helper()
	again := replanned(path, req)
	m := PlanModel(again, nil, -1)
	var want, got []string
	for _, n := range again {
		want = append(want, string(n.ID))
	}
	for _, s := range m.Body {
		id := string(again[s.Index].ID)
		if s.Kind == ShowAborted {
			id = fmt.Sprintf("%s#%d", id, s.Call)
		}
		got = append(got, id)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("planned again %v, want %v", got, want)
	}
	v, err := Fold("r", entriesOf(again, nil))
	if err != nil || len(v.Open) != 0 {
		t.Fatalf("a request is not a closed history: open %+v, %v", v.Open, err)
	}
}

// checkCurrentEpoch: the plan and FoldContext agree on the current epoch.
// Each injection of path carries an epoch, in turn as an older node, as a
// native entry (a live injection only: a native entry has no superseded
// form) and not at all.
func checkCurrentEpoch(t *testing.T, path []PlanItem, runs []kernel.RunID) {
	t.Helper()
	es := entriesOf(path, runs)
	timeline := make([]wire.PathEntry, len(es))
	items := make([]PlanItem, len(es))
	for i, e := range es {
		if n, ok := e.(wire.Node); ok && n.Role == wire.RoleInjection {
			switch i % 3 {
			case 0:
				n.ContextEpoch = &wire.ContextEpoch{}
				e = n
			case 1:
				if !n.Superseded {
					e = wire.ContextEpochEntry{}
				}
			}
		}
		timeline[i] = wire.PathEntry{Ref: wire.NodeRef{Branch: "b", Seq: kernel.Seq(i + 2)}, Entry: e}
		items[i] = PlanItemOf(timeline[i])
	}
	if got, want := CurrentEpoch(items), FoldContext(timeline).EpochIndex; got != want {
		t.Fatalf("plan's current epoch %d, FoldContext's %d", got, want)
	}
}

// foldModel is what a history folds to, stated from the wire rules alone: a
// result answers a call still open from the last assistant node, and no
// other node follows while a call is open.
type foldModel struct {
	malformed bool
	committed int
	open      []string
	round     PlanItem
	cut       kernel.RunID
	last      wire.Role
}

func modelFold(path []PlanItem, runs []kernel.RunID, run kernel.RunID) foldModel {
	var m foldModel
	pending := map[string]int{}
	for i, n := range path {
		if n.Superseded {
			continue
		}
		open := 0
		for _, c := range pending {
			open += c
		}
		switch {
		case n.Role == wire.RoleTool:
			if pending[n.Answers] == 0 {
				return foldModel{malformed: true}
			}
			pending[n.Answers]--
		case open > 0:
			return foldModel{malformed: true}
		case n.Role == wire.RoleAssistant:
			if runs[i] == run {
				m.committed++
			}
			m.round, m.cut = n, ""
			if n.Incomplete {
				m.cut = runs[i]
			}
			for _, c := range n.Calls {
				pending[c]++
			}
		default:
			m.cut = ""
		}
		m.last = n.Role
	}
	for id, c := range pending {
		for range c {
			m.open = append(m.open, id)
		}
	}
	slices.Sort(m.open)
	return m
}

// checkFold: Fold refuses exactly the histories that break the wire rules,
// at the same prefix as the model, and otherwise reports what the model
// does; entries other than nodes change nothing.
func checkFold(t *testing.T, path []PlanItem, runs []kernel.RunID) {
	t.Helper()
	es := entriesOf(path, runs)
	for k := range len(es) + 1 {
		_, err := Fold("r", es[:k])
		if bad := modelFold(path[:k], runs[:k], "r").malformed; bad != (err != nil) || err != nil && !errors.Is(err, ErrMalformedHistory) {
			t.Fatalf("prefix of %d nodes: err = %v, model malformed = %v", k, err, bad)
		}
	}
	v, err := Fold("r", es)
	if err != nil {
		return
	}
	want := modelFold(path, runs, "r")
	var open []string
	for _, c := range v.Open {
		open = append(open, c.WireID)
		if c.Key.Node != want.round.ID || c.Key.Ordinal >= len(want.round.Calls) || want.round.Calls[c.Key.Ordinal] != c.WireID {
			t.Fatalf("open call %+v is not a call of the last round %s %v", c, want.round.ID, want.round.Calls)
		}
	}
	slices.Sort(open)
	if v.Committed != want.committed || v.CutRun != want.cut || v.LastRole != want.last || !slices.Equal(open, want.open) {
		t.Fatalf("folded committed %d cut %q last %q open %v, want %d %q %q %v", v.Committed, v.CutRun, v.LastRole, open, want.committed, want.cut, want.last, want.open)
	}
	var spaced []wire.Entry
	for _, e := range es {
		spaced = append(spaced, wire.Segment{Summary: "s"}, e)
	}
	if again, err := Fold("r", spaced); err != nil || !reflect.DeepEqual(again, v) {
		t.Fatalf("segments between nodes changed the view: %+v, %v, want %+v", again, err, v)
	}
}

// The request a run sends and the view it folds hold their rules on any
// history, orphan results, cut rounds, repeated and empty call ids and
// hidden turns included. The seed is fixed; a failure prints the bytes.
func TestHistoriesKeepTheRequestAndFoldRules(t *testing.T) {
	t.Parallel()
	const histories = 4000
	rng := rand.New(rand.NewPCG(7, 11))
	var total seen
	for range histories {
		raw := make([]byte, 1+rng.IntN(48))
		for i := range raw {
			raw[i] = byte(rng.Uint32())
		}
		s := checkHistory(t, raw)
		total.wellFormed += s.wellFormed
		total.texts += s.texts
		total.aborts += s.aborts
	}
	t.Logf("%d histories: %d well formed, %d shown texts, %d stand-ins", histories, total.wellFormed, total.texts, total.aborts)
	if total.wellFormed < histories/10 || histories-total.wellFormed < histories/10 {
		t.Fatalf("%d of %d histories well formed: one side of the Fold rule is barely exercised", total.wellFormed, histories)
	}
	if total.texts == 0 || total.aborts == 0 {
		t.Fatalf("shown texts %d, stand-ins %d: a branch of the request is never reached", total.texts, total.aborts)
	}
}

func FuzzHistoryRules(f *testing.F) {
	rng := rand.New(rand.NewPCG(3, 5))
	for range 24 {
		raw := make([]byte, 1+rng.IntN(32))
		for i := range raw {
			raw[i] = byte(rng.Uint32())
		}
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) <= 160 {
			checkHistory(t, raw)
		}
	})
}
