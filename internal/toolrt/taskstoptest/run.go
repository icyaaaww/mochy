// Package taskstoptest is the contract suite every toolrt.TaskStopper must
// pass: the id form, the result's shape, idempotent stops, the true end
// reason on a repeat, and that only the creating owner and tree may stop a
// task, anyone else being told it does not exist.
package taskstoptest

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/toolrt"
)

// StatusCancelled is the status of a task a stop ended.
const StatusCancelled = "cancelled"

// Subject is one TaskStopper under test.
type Subject struct {
	// Stopper is the instance under test.
	Stopper toolrt.TaskStopper
	// Create makes a live task and returns the scope of the call that
	// created it and its id. The scope must have Owner and Tree set; the
	// suite derives the foreign scopes from it.
	Create func(t *testing.T) (toolrt.Scope, string)
	// End ends the live task id for a reason other than a stop and returns
	// the status a stop then reports, which must not be StatusCancelled.
	End func(t *testing.T, id string) string
}

type testCase struct {
	name string
	fn   func(t *testing.T, s Subject)
}

var cases = []testCase{
	{"IDForm", idForm},
	{"StopCancels", stopCancels},
	{"StopAgainSameAnswer", stopAgain},
	{"UnknownIDNotFound", unknownID},
	{"ForeignScopeNotFound", foreignScope},
	{"EndedKeepsItsReason", endedReason},
}

// Run runs every contract case, each against a Subject from newSubject.
func Run(t *testing.T, newSubject func(t *testing.T) Subject) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.fn(t, newSubject(t)) })
	}
}

func idForm(t *testing.T, s Subject) {
	_, id := s.Create(t)
	if !toolrt.IsMonitorTaskID(id) {
		t.Fatalf("Create id = %q, not in the form TaskStop routes", id)
	}
}

func stopCancels(t *testing.T, s Subject) {
	sc, id := s.Create(t)
	wantStatus(t, stop(t, s, sc, id), id, StatusCancelled)
}

func stopAgain(t *testing.T, s Subject) {
	sc, id := s.Create(t)
	first := stop(t, s, sc, id)
	if again := stop(t, s, sc, id); again != first {
		t.Fatalf("second stop = %s, want the first answer %s", again, first)
	}
	wantStatus(t, first, id, StatusCancelled)
}

func unknownID(t *testing.T, s Subject) {
	sc, id := s.Create(t)
	unknown := "m" + strings.Repeat("0", 32)
	if unknown == id {
		unknown = "m" + strings.Repeat("f", 32)
	}
	wantNotFound(t, s, sc, unknown)
}

// foreignScope stops from another tree of the same owner and from another
// owner on the same tree; neither may see the task, and it must still be
// live afterwards: End's reason, not a stop's, is what the owner then reads.
func foreignScope(t *testing.T, s Subject) {
	sc, id := s.Create(t)
	otherTree, otherOwner := sc, sc
	otherTree.Tree = sc.Tree + "-other"
	otherOwner.Owner = sc.Owner + "-other"
	wantNotFound(t, s, otherTree, id)
	wantNotFound(t, s, otherOwner, id)
	reason := end(t, s, id)
	wantStatus(t, stop(t, s, sc, id), id, reason)
}

func endedReason(t *testing.T, s Subject) {
	sc, id := s.Create(t)
	reason := end(t, s, id)
	first := stop(t, s, sc, id)
	wantStatus(t, first, id, reason)
	if again := stop(t, s, sc, id); again != first {
		t.Fatalf("second stop of an ended task = %s, want %s", again, first)
	}
}

func end(t *testing.T, s Subject, id string) string {
	t.Helper()
	reason := s.End(t, id)
	if reason == "" || reason == StatusCancelled {
		t.Fatalf("End reason = %q, want an end other than a stop", reason)
	}
	return reason
}

func stop(t *testing.T, s Subject, sc toolrt.Scope, id string) string {
	t.Helper()
	text, err := s.Stopper.StopTask(t.Context(), sc, id)
	if err != nil {
		t.Fatalf("StopTask(%s): %v", id, err)
	}
	return text
}

func wantNotFound(t *testing.T, s Subject, sc toolrt.Scope, id string) {
	t.Helper()
	text, err := s.Stopper.StopTask(t.Context(), sc, id)
	if !errors.Is(err, toolrt.ErrTaskNotFound) {
		t.Fatalf("StopTask(%s) from owner %q tree %q = %q, %v; want ErrTaskNotFound", id, sc.Owner, sc.Tree, text, err)
	}
}

// wantStatus checks text is exactly {"id","tool","status"} for a Monitor.
func wantStatus(t *testing.T, text, id, status string) {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("stop result %q is not a JSON object: %v", text, err)
	}
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, []string{"id", "status", "tool"}) {
		t.Fatalf("stop result keys = %v, want id, status, tool", keys)
	}
	if got["id"] != id || got["tool"] != "Monitor" || got["status"] != status {
		t.Fatalf("stop result = %s, want id %s, tool Monitor, status %s", text, id, status)
	}
}
