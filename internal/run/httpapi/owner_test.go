package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// TestAnotherOwnersBranch: every admission route refuses a branch or tree
// of another owner with 403, whatever the branch's state, and writes
// nothing; a branch or tree that does not exist is 404.
func TestAnotherOwnersBranch(t *testing.T) {
	t.Parallel()
	servers(t, func(t *testing.T, s *server) {
		no := s.rowNo(t, "b1", 0)
		busy := s.do(t, "POST", "/branches/b1/messages", "o1", msgBody("busy"))
		if busy.Code != http.StatusAccepted || busy.Body["queued"] != false {
			t.Fatalf("o1's send: %d %v", busy.Code, busy.Body)
		}
		for _, c := range []struct {
			name, path, body string
			code             int
		}{
			{"send on a busy branch", "/branches/b1/messages", msgBody("x1"), 403},
			{"send on an idle branch", "/branches/b2/messages", msgBody("x2"), 403},
			{"send now on a busy branch", "/branches/b1/send-now", msgBody("x3"), 403},
			{"send now on an idle branch", "/branches/b2/send-now", msgBody("x4"), 403},
			{"continue", "/branches/b2/continue", `{"key":"x5"}`, 403},
			{"regenerate", "/branches/b2/regenerate", `{"key":"x6"}`, 403},
			{"regenerate naming the tree", "/branches/b2/regenerate", `{"key":"x7","tree":"t2"}`, 403},
			{"fork at a node", "/trees/t1/fork", `{"key":"x8","from":"n2","message":{"content":"x"}}`, 403},
			{"fork at a number", "/trees/t1/fork", fmt.Sprintf(`{"key":"x9","from_no":%d,"message":{"content":"x"}}`, no), 403},
			{"fork from the root", "/trees/t1/fork", `{"key":"x10","from_root":true,"message":{"content":"x"}}`, 403},
			{"send on a missing branch", "/branches/nope/messages", msgBody("x11"), 404},
			{"fork from the root of a missing tree", "/trees/nope/fork", `{"key":"x12","from_root":true,"message":{"content":"x"}}`, 404},
		} {
			before := s.rows(t)
			if got := s.do(t, "POST", c.path, "o2", c.body); got.Code != c.code {
				t.Errorf("%s: %d %v, want %d", c.name, got.Code, got.Body, c.code)
			}
			if after := s.rows(t); after != before {
				t.Errorf("%s wrote rows: %+v, before %+v", c.name, after, before)
			}
		}
	})
}

// rowCounts counts, across every owner, the rows an admission writes.
type rowCounts struct{ Branches, Log, Inbox, Runs, Execs, Stops, Work int }

func (s *server) rows(t *testing.T) rowCounts {
	t.Helper()
	var c rowCounts
	err := s.w.DB.Read(context.Background(), func(_ context.Context, rh store.Snapshot) error {
		return query.Of(rh).QueryRow(`SELECT (SELECT COUNT(*) FROM conv_branches), (SELECT COUNT(*) FROM conv_log),
			(SELECT COUNT(*) FROM inbox_items), (SELECT COUNT(*) FROM execution_runs),
			(SELECT COUNT(*) FROM execution_executions), (SELECT COUNT(*) FROM execution_early_stops),
			(SELECT COUNT(*) FROM work_items)`).
			Scan(&c.Branches, &c.Log, &c.Inbox, &c.Runs, &c.Execs, &c.Stops, &c.Work)
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
