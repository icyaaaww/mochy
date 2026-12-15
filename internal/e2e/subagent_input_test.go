//go:build e2e

package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// Exercise follow-up input queued onto a running background subagent on both
// engines.
func TestRunningSubagentAcceptsFollowUp(t *testing.T) {
	t.Parallel()
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			s := startServer(t, "server", eng.dsn(t), filepath.Join(t.TempDir(), "state"))
			parent, child := fakeoai.New(t), fakeoai.New(t)
			childPreset := s.configureAgentFor(child, "child", "agent")
			parentPreset := s.configureAgentFor(parent, "parent", "agent")
			hold := fakeoai.NewGate()
			child.Enqueue(held(hold, "first-child-answer"), fakeoai.Text("amended-child-answer"))
			parent.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "child", Name: "Agent", Arguments: jsonArgs(map[string]any{
				"description": "Work", "prompt": "Start work", "agent_id": childPreset, "run_in_background": true,
			})}}}, fakeoai.Text("child-started"))
			adm := s.newTree(parentPreset, "delegate")
			reached(t, hold)
			feed := s.activityEvents()
			snap := feed.until(t, "child session", testkit.Patience, func(u activityUpdate) bool { return branchByToolCall(u, adm.Branch, "child") != "" })
			branch := branchByToolCall(snap, adm.Branch, "child")
			eventually(t, "parent finished dispatching", func() bool { return s.activity()[adm.Branch].idleWith("succeeded") })
			parent.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "follow", Name: "Agent", Arguments: jsonArgs(map[string]any{
				"session_id": branch, "prompt": "include the additional requirement",
			})}}}, fakeoai.Text("follow-up-accepted"), fakeoai.Text("report-received"), fakeoai.Text("final-report-received"))
			s.send(adm.Branch, parentPreset, "add a requirement")
			eventually(t, "follow-up receipt", func() bool {
				reqs := parent.ChatRequests()
				return len(reqs) >= 4 && strings.Contains(string(reqs[len(reqs)-1].Body), "status: queued") && s.activity()[adm.Branch].idleWith("succeeded")
			})
			if len(child.ChatRequests()) != 1 {
				t.Fatal("follow-up started a concurrent model call")
			}
			hold.Release()
			eventually(t, "amended result returned", func() bool {
				reqs := parent.ChatRequests()
				if len(reqs) < 5 || !strings.Contains(string(reqs[len(reqs)-1].Body), "amended-child-answer") {
					return false
				}
				rows := s.activity()
				return rows[adm.Branch].idleWith("succeeded") && rows[branch].idleWith("succeeded")
			})
			reqs := child.ChatRequests()
			if len(reqs) != 2 || strings.Count(string(reqs[1].Body), "include the additional requirement") != 1 {
				t.Fatalf("child input delivery: %s", fmt.Sprint(reqs))
			}
			reports := parent.ChatRequests()
			if len(reports) != 5 && len(reports) != 6 {
				t.Fatalf("parent requests = %d, want one or two reports after the receipt", len(reports))
			}
			if strings.Count(string(reports[len(reports)-1].Body), "amended-child-answer") != 1 {
				t.Fatal("duplicate result report")
			}
			s.checkReply(branch, "amended-child-answer", "completed")
			want := "report-received"
			if len(reports) == 6 {
				want = "final-report-received"
			}
			s.checkReply(adm.Branch, want, "completed")
		})
	}
}
