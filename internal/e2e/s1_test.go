//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestS1StreamUsageResume(t *testing.T) { s1(t, sqliteEngine) }

// s1: a message streams its reply; the client drops mid-stream and
// resumes with Last-Event-ID, missing and repeating nothing; the call
// leaves exactly one usage record.
func s1(t *testing.T, eng engine) *transcript {
	gate := fakeoai.NewGate()
	up := fakeoai.New(t, fakeoai.Reply{Content: []string{"Hel", "lo ", "wor", "ld"}, Hold: gate, HoldBefore: 2,
		Usage: &fakeoai.Usage{PromptTokens: 11, CompletionTokens: 4, TotalTokens: 15}})
	dir := t.TempDir()
	s := startServer(t, "server", eng.dsn(t), filepath.Join(dir, "state"))
	preset := s.configure(up)
	start := time.Now().UTC().Add(-time.Minute)
	a := s.newTree(preset, "hi")

	// The upstream holds after two pieces; the server's stream may trail
	// it by a delta, so the client drops after the first one.
	first := s.follow(a.Exec, "")
	before := first.until(t, func(e event) bool { return e.Type == "TEXT_MESSAGE_CONTENT" })
	<-gate.Reached()
	first.close()
	gate.Release()

	last := before[len(before)-1].ID
	after := s.follow(a.Exec, last).toEnd(t)
	if got := text(append(before, after...)); got != "Hello world" {
		t.Fatalf("streamed text = %q, want %q", got, "Hello world")
	}
	if after[0].Type != "CUSTOM" || after[0].Name != "protocol" {
		t.Fatalf("resumed stream starts with %s, want the protocol frame", types(after[:1]))
	}
	if got, want := after[1].ID, nextID(t, last); got != want {
		t.Fatalf("first resumed id = %s, want %s right after %s", got, want, last)
	}
	if end := after[len(after)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("stream ended with %s", end.Raw)
	}

	tr := newTranscript()
	tr.events("before", before)
	tr.events("after", after)
	tr.history("history", s.history(a.Branch))
	usage := s.waitUsage(a.Tree, start, 1)
	if u := usage[0]; u.Status != "completed" || u.Usage == nil || u.Usage.Input != 11 || u.Usage.Output != 4 {
		t.Fatalf("usage record = %+v", u)
	}
	tr.add("usage %s in=%d out=%d", usage[0].Status, usage[0].Usage.Input, usage[0].Usage.Output)
	return tr
}

// nextID is the cursor right after id within its gen.
func nextID(t *testing.T, id string) string {
	var gen, off int
	if _, err := fmt.Sscanf(id, "%d.%d", &gen, &off); err != nil {
		t.Fatalf("event id %q: %v", id, err)
	}
	return fmt.Sprintf("%d.%d", gen, off+1)
}

// usageRow is one usage request record.
type usageRow struct {
	RequestID string `json:"request_id"`
	RunID     string `json:"run_id"`
	Status    string `json:"status"`
	Usage     *struct {
		Input  int64 `json:"input"`
		Output int64 `json:"output"`
	} `json:"usage"`
}

// usage lists the usage records of tree since from.
func (c *client) usage(tree string, from time.Time) []usageRow {
	c.t.Helper()
	q := url.Values{"from": {from.Format(time.RFC3339)}, "to": {time.Now().UTC().Add(time.Hour).Format(time.RFC3339)},
		"tree": {tree}}
	var out struct {
		Requests []usageRow `json:"requests"`
	}
	c.call(http.MethodGet, "/api/usage/requests?"+q.Encode(), nil, http.StatusOK, &out)
	return out.Requests
}

// waitUsage waits until tree has n settled records and no open one, then
// checks it stays at n: the record is written by the attempt's own
// transaction and may trail the stream by a moment.
func (c *client) waitUsage(tree string, from time.Time, n int) []usageRow {
	c.t.Helper()
	var rows []usageRow
	eventually(c.t, "usage records", func() bool {
		rows = c.usage(tree, from)
		for _, r := range rows {
			if r.Status == "open" {
				return false
			}
		}
		return len(rows) >= n
	})
	if len(rows) != n {
		c.t.Fatalf("usage records = %+v, want %d", rows, n)
	}
	return rows
}
