//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// engine opens a fresh store for one scenario and returns its DSN.
type engine struct {
	name string
	dsn  func(t *testing.T) string
}

var sqliteEngine = engine{"sqlite", func(t *testing.T) string {
	return "sqlite:" + filepath.Join(t.TempDir(), "db")
}}

// pgEngine skips the test when TEST_DATABASE_DSN is unset (fails it with
// MOCHY_REQUIRE_PG=1).
var pgEngine = engine{"pg", matrix.PGDatabase}

// transcript is the normalized record of a scenario: the events a client
// keeps once round resets are applied, and the committed history, with
// every generated id replaced by its order of first appearance. Cursor
// ids are left out: how many gens a run took is the store's timing, not
// what the client ends up showing.
type transcript struct {
	lines []string
	ids   map[string]string
}

func newTranscript() *transcript { return &transcript{ids: map[string]string{}} }

// id names v by the order it first appeared in.
func (tr *transcript) id(v string) string {
	if v == "" {
		return ""
	}
	if n, ok := tr.ids[v]; ok {
		return n
	}
	n := fmt.Sprintf("#%d", len(tr.ids)+1)
	tr.ids[v] = n
	return n
}

func (tr *transcript) add(format string, args ...any) {
	tr.lines = append(tr.lines, fmt.Sprintf(format, args...))
}

// events records what a client keeps of es.
func (tr *transcript) events(label string, es []event) {
	for _, e := range visible(es) {
		var v struct {
			MessageID  string `json:"messageId"`
			ToolCallID string `json:"toolCallId"`
		}
		_ = json.Unmarshal([]byte(e.Raw), &v)
		tr.add("%s %s %s msg=%s call=%s delta=%q code=%s value=%s", label, e.Type, e.Name,
			tr.id(v.MessageID), tr.id(v.ToolCallID), e.Delta, e.Code, tr.value(e.Value))
	}
}

// value is raw with the message id it names, as message_usage does, normalized.
func (tr *transcript) value(raw json.RawMessage) string {
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	id, ok := v["message_id"].(string)
	if !ok {
		return string(raw)
	}
	v["message_id"] = tr.id(id)
	b, err := json.Marshal(v)
	if err != nil {
		return string(raw)
	}
	return string(b)
}

// sameCallIDs checks that every TOOL_CALL_RESULT a client keeps of the
// streams answers a TOOL_CALL_START under the same id: a client finds the
// call card by it.
func sameCallIDs(t *testing.T, streams ...[]event) {
	t.Helper()
	started := map[string]bool{}
	for _, es := range streams {
		for _, e := range visible(es) {
			var v struct {
				ToolCallID string `json:"toolCallId"`
			}
			_ = json.Unmarshal([]byte(e.Raw), &v)
			switch e.Type {
			case "TOOL_CALL_START":
				started[v.ToolCallID] = true
			case "TOOL_CALL_RESULT":
				if !started[v.ToolCallID] {
					t.Fatalf("TOOL_CALL_RESULT %q answers no TOOL_CALL_START (started %v)", v.ToolCallID, started)
				}
			}
		}
	}
}

func (tr *transcript) String() string { return strings.Join(tr.lines, "\n") }

// entry is one history entry as GET /branches/{id}/history returns it.
type entry struct {
	Kind string `json:"kind"`
	Body struct {
		ID         string `json:"id"`
		Role       string `json:"role"`
		Incomplete bool   `json:"incomplete"`
		Superseded bool   `json:"superseded"`
		Origin     struct {
			Run string `json:"run"`
		} `json:"origin"`
		Parts []struct {
			Type string `json:"t"`
			Text string `json:"text"`
			Key  string `json:"key"`
		} `json:"parts"`
		ToolCalls []struct {
			Name string `json:"name"`
		} `json:"tool_calls"`
	} `json:"body"`
	Raw json.RawMessage `json:"-"`
}

func (e entry) text() string {
	var b strings.Builder
	for _, p := range e.Body.Parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// history reads the visible committed history of branch, skipping hidden
// entries: RoleInjection nodes (reminders, and context entries as older
// history stores them) and context entries of their own kind.
func (c *client) history(branch string) []entry {
	c.t.Helper()
	var out struct {
		Entries []json.RawMessage `json:"entries"`
	}
	c.call(http.MethodGet, "/api/branches/"+branch+"/history", nil, http.StatusOK, &out)
	es := make([]entry, 0, len(out.Entries))
	for _, raw := range out.Entries {
		var e entry
		if err := json.Unmarshal(raw, &e); err != nil {
			c.t.Fatalf("history entry %s: %v", raw, err)
		}
		if e.Kind == "node" && e.Body.Role == "injection" || e.Kind == "context_epoch" || e.Kind == "context_delta" {
			continue
		}
		e.Raw = raw
		es = append(es, e)
	}
	return es
}

// historyLines records branch's history: kind, role and text per entry.
func (tr *transcript) history(label string, es []entry) {
	for _, e := range es {
		tr.add("%s %s %s %q", label, e.Kind, e.Body.Role, e.text())
	}
}

// eventually polls cond until it holds or a minute passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
