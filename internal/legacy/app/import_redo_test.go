package app

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// The three users of the fixture, in the order the import takes them. The
// first keeps its sub as the Owner; the others get minted Owners.
const (
	bob                       = "auth0|bob"
	carol                     = "auth0|carol"
	bobOwner   kernel.OwnerID = "minted1"
	carolOwner kernel.OwnerID = "minted2"
)

var errDisk = errors.New("disk full")

// ownerRows is everything an import wrote for one Owner, one field per kind
// of write.
type ownerRows struct {
	Accounts []string
	Requests []request
	Trees    []convapp.RestoreTree
	Receipts []convdomain.ImportReceipt
	Records  []usagedomain.Snapshot
	Balances []usageapp.RestoredBalance
	Memory   []memoryapp.RestoredState
	Runs     []actapp.RestoredRun
	Unread   []kernel.BranchID
	Presets  map[agentdomain.PresetID]agentdomain.Spec
	Space    map[string]string
	Folders  []string
}

func only[T any](xs []T, ownerOf func(T) kernel.OwnerID, o kernel.OwnerID) []T {
	var out []T
	for _, x := range xs {
		if ownerOf(x) == o {
			out = append(out, x)
		}
	}
	return out
}

// rowsOf copies what the sink holds for o.
func rowsOf(s *sink, o kernel.OwnerID) ownerRows {
	return ownerRows{
		Accounts: only(s.accounts, func(a string) kernel.OwnerID { p := strings.Split(a, "|"); return kernel.OwnerID(p[len(p)-2]) }, o),
		Requests: only(s.requests, func(r request) kernel.OwnerID { return r.owner }, o),
		Trees:    only(s.trees, func(t convapp.RestoreTree) kernel.OwnerID { return t.Owner }, o),
		Receipts: only(s.receipts, func(r convdomain.ImportReceipt) kernel.OwnerID { return r.Owner }, o),
		Records:  only(s.records, func(r usagedomain.Snapshot) kernel.OwnerID { return r.Attribution.Owner }, o),
		Balances: only(s.balances, func(b usageapp.RestoredBalance) kernel.OwnerID { return b.Owner }, o),
		Memory:   only(s.memory, func(m memoryapp.RestoredState) kernel.OwnerID { return m.Owner }, o),
		Runs:     slices.Clone(s.runsBy[o]),
		Unread:   slices.Clone(s.unreadBy[o]),
		Presets:  maps.Clone(s.presetsBy[o]),
		Space:    maps.Clone(s.ownerSpace[o]),
		Folders:  slices.Clone(s.foldersBy[o]),
	}
}

// storeState is a copy of the new deployment's side of an import.
type storeState struct {
	Reserved int64
	Minted   int
	Rows     map[kernel.OwnerID]ownerRows
}

func stateOf(s *sink) storeState {
	st := storeState{Reserved: s.reserved, Minted: s.minted, Rows: map[kernel.OwnerID]ownerRows{}}
	for _, o := range []kernel.OwnerID{alice, bobOwner, carolOwner} {
		st.Rows[o] = rowsOf(s, o)
	}
	return st
}

// emptyFields names the kinds of write o has none of.
func emptyFields(o ownerRows) []string {
	var out []string
	v := reflect.ValueOf(o)
	for i := range v.NumField() {
		if v.Field(i).Len() == 0 {
			out = append(out, v.Type().Field(i).Name)
		}
	}
	return out
}

// differing names the kinds of write that differ between a and b.
func differing(a, b ownerRows) []string {
	var out []string
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	for i := range va.NumField() {
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			out = append(out, va.Type().Field(i).Name)
		}
	}
	return out
}

// keeping is o with only the named kinds of write.
func keeping(o ownerRows, names ...string) ownerRows {
	var out ownerRows
	src, dst := reflect.ValueOf(o), reflect.ValueOf(&out).Elem()
	for _, n := range names {
		dst.FieldByName(n).Set(src.FieldByName(n))
	}
	return out
}

// threeUsers is an old database and blob store of three users who each have
// something for every step of the import: a tree with a run and a receipt,
// an agent, a preference, two usage events and a balance, a memory output,
// a memory file, and three cloud files in two folders.
func threeUsers() (*v0, blobs) {
	v, b := newV0(), blobs{}
	for i, u := range []struct{ user, tag string }{{alice, "a"}, {bob, "b"}, {carol, "c"}} {
		first := int64(10*i + 1)
		tree, session, source := "tree_"+u.tag, "session_"+u.tag, "src-session_"+u.tag
		v.users = append(v.users, u.user)
		oneTree(v, u.user, tree, session, first)
		v.runs[tree] = []Run{{ID: "run-" + u.tag, Session: session, Status: "succeeded", Final: first + 1}}
		v.unread[tree] = []string{session}
		v.receipts[u.user] = []Receipt{{Source: "cli", Key: "k-" + u.tag, Hash: "h" + u.tag, Tree: tree, Session: session,
			MessageIDs: []int64{first, first + 1}}}
		v.prefs[u.user] = data(map[string]bool{"memory_enabled": true})
		v.agents[u.user] = []Agent{{ID: "agent_" + u.tag, Name: "Agent " + u.tag, Model: "m1"}}
		v.usage[u.user] = []UsageEvent{{ID: first, UserName: "User " + u.tag, Model: "m1", Success: true, CreatedAt: at(i)},
			{ID: first + 1, Model: "m1", Success: true, CreatedAt: at(i + 1)}}
		v.credits[u.user] = []Credit{{Provider: "managed:official", Balance: int64(100 * (i + 1))}}
		v.memory[u.user] = MemoryRows{Outputs: []Stage1Output{{ThreadID: source, SourceUpdatedAt: 5, Summary: "s" + u.tag}},
			Watermarks: map[string]int64{source: 5}, MaxThreadCount: 1, NotBefore: 9}
		root := "u/" + u.user + "/"
		for k, content := range map[string]string{"docs/a.md": "a " + u.tag, "docs/b.md": "b " + u.tag, "notes.txt": "n " + u.tag,
			".agents/memories/memory_summary.md": "m " + u.tag} {
			b[root+k] = []byte(content)
		}
		b[root+"docs/"], b[root+"empty/"] = nil, nil
	}
	return v, b
}

func importThree(t *testing.T, v *v0, b blobs, s *sink) (*Report, error) {
	t.Helper()
	return importer(v, b, s, oidcID, oldKey).Do(t.Context())
}

// An import that stops in the middle of a user leaves the users before it
// written whole, the one it stopped in written up to the step that failed,
// and the users after it untouched; the error names the user. Run again on
// that store it is refused before it writes, so nothing is duplicated: the
// way back is an empty store.
func TestImportCrashInOneUserLeavesTheEarlierOnesWhole(t *testing.T) {
	v, b := threeUsers()
	ref := newSink()
	refRep, err := importThree(t, v, b, ref)
	if err != nil || !refRep.Clean() {
		t.Fatalf("import into an empty store: %v, %+v", err, refRep)
	}
	full := stateOf(ref)
	for _, o := range []kernel.OwnerID{alice, bobOwner, carolOwner} {
		if empty := emptyFields(full.Rows[o]); len(empty) != 0 {
			t.Fatalf("the fixture gives %s nothing for %v; a step would go unchecked", o, empty)
		}
	}
	for _, tc := range []struct {
		name  string
		crash func(s *sink)
		// kept are the kinds of write the second user has when the import
		// stops in him; trees and usage are the report's counts.
		kept         []string
		trees, usage int
	}{
		{"usage write", func(s *sink) { s.usageErr[bobOwner] = errDisk }, []string{"Accounts", "Requests", "Presets", "Trees", "Runs", "Unread"}, 2, 2},
		{"tree write", func(s *sink) { s.failTree["tree_b"] = errDisk }, []string{"Accounts", "Requests", "Presets"}, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSink()
			tc.crash(s)
			rep, err := importThree(t, v, b, s)
			if !errors.Is(err, errDisk) || !strings.Contains(err.Error(), fmt.Sprintf("%q", bob)) {
				t.Fatalf("the import stopped with %v, want the failure of user %q", err, bob)
			}
			if !reflect.DeepEqual(rep.Accounts, refRep.Accounts[:2]) || rep.Trees != tc.trees || rep.Usage != tc.usage ||
				rep.Receipts != 1 || rep.CloudFiles != 3 || rep.MemoryOutputs != 1 {
				t.Errorf("report of the stopped import: %+v", rep)
			}
			got := stateOf(s)
			if d := differing(got.Rows[alice], full.Rows[alice]); len(d) != 0 {
				t.Errorf("the user before the failure is not whole: %v differ", d)
			}
			if d := differing(got.Rows[bobOwner], keeping(full.Rows[bobOwner], tc.kept...)); len(d) != 0 {
				t.Errorf("the user the import stopped in has %v differing from the steps before the failure", d)
			}
			if d := differing(got.Rows[carolOwner], ownerRows{}); len(d) != 0 {
				t.Errorf("the user after the failure was written: %v", d)
			}

			// The cause is gone, but the store is not empty.
			clear(s.usageErr)
			clear(s.failTree)
			again, err := importThree(t, v, b, s)
			if !errors.Is(err, ErrTargetNotEmpty) || len(again.Accounts) != 0 {
				t.Fatalf("a second import into the same store: %v, %+v; want it refused", err, again)
			}
			if !reflect.DeepEqual(got, stateOf(s)) {
				t.Error("the refused import wrote")
			}
		})
	}
	if pv, pb := threeUsers(); !reflect.DeepEqual(v, pv) || !reflect.DeepEqual(b, pb) {
		t.Error("an import changed the old database or its blobs")
	}
}
