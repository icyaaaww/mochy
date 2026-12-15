//go:build e2e

package e2e

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// Exercise the advertised tools through model calls on both engines,
// including a reply from an independent tree.
func TestSessionsDiscoverSendReadReply(t *testing.T) {
	t.Parallel()
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			s := startServer(t, "server", eng.dsn(t), filepath.Join(t.TempDir(), "state"))
			source, target := fakeoai.New(t), fakeoai.New(t)
			sender := s.configureAgentFor(source, "sender", "agent")
			receiver := s.configureAgentFor(target, "receiver", "agent")
			target.Enqueue(fakeoai.Text("ready for a question"))
			peer := s.newTree(receiver, "introduce yourself")
			eventually(t, "target idle", func() bool { return len(target.ChatRequests()) == 1 && s.activity()[peer.Branch].idleWith("succeeded") })
			source.Enqueue(fakeoai.Text("sender ready"))
			home := s.newTree(sender, "introduce yourself")
			eventually(t, "source idle", func() bool { return len(source.ChatRequests()) == 1 && s.activity()[home.Branch].idleWith("succeeded") })
			call := func(id, name string, args map[string]any) fakeoai.Reply {
				return fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: id, Name: name, Arguments: jsonArgs(args)}}}
			}
			hold := fakeoai.NewGate()
			target.Enqueue(fakeoai.Reply{Hold: hold, ToolCalls: []fakeoai.ToolCall{{ID: "answer", Name: "SendMessage", Arguments: jsonArgs(map[string]any{"to": home.Branch, "message": "the answer is seven"})}}}, fakeoai.Text("answered"))
			source.Enqueue(call("list", "ListSessions", map[string]any{}), call("read", "ReadSession", map[string]any{"session_id": peer.Branch}), call("ask", "SendMessage", map[string]any{"to": peer.Branch, "message": "what is the answer?"}), fakeoai.Text("waiting for reply"), fakeoai.Text("reply received"))
			s.send(home.Branch, sender, "find the other session and ask")
			reached(t, hold)
			eventually(t, "receipt before peer finishes", func() bool { return len(source.ChatRequests()) >= 5 && s.activity()[home.Branch].idleWith("succeeded") })
			var body struct {
				Messages []struct {
					Role    string
					Content json.RawMessage
					Call    string `json:"tool_call_id"`
				}
			}
			if err := json.Unmarshal(source.ChatRequests()[4].Body, &body); err != nil {
				t.Fatal(err)
			}
			found := map[string]bool{}
			for _, msg := range body.Messages {
				if msg.Role != "tool" {
					continue
				}
				var content string
				if err := json.Unmarshal(msg.Content, &content); err != nil {
					t.Fatal(err)
				}
				switch msg.Call {
				case "list":
					found[msg.Call] = strings.Contains(content, peer.Branch)
				case "read":
					found[msg.Call] = strings.Contains(content, "ready for a question")
				case "ask":
					found[msg.Call] = strings.Contains(content, `"success":true`) && strings.Contains(content, peer.Branch)
				}
			}
			if !found["list"] || !found["read"] || !found["ask"] {
				t.Fatalf("session tool results: %+v", body.Messages)
			}
			s.checkReply(home.Branch, "waiting for reply", "completed")
			hold.Release()
			eventually(t, "peer reply", func() bool {
				reqs := source.ChatRequests()
				if len(reqs) != 6 || !strings.Contains(string(reqs[5].Body), "the answer is seven") {
					return false
				}
				rows := s.activity()
				return rows[home.Branch].idleWith("succeeded") && rows[peer.Branch].idleWith("succeeded")
			})
			s.checkReply(peer.Branch, "answered", "completed")
			s.checkReply(home.Branch, "reply received", "completed")
		})
	}
}
