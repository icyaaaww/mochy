//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// A reply that goes wrong on the wire ends one of two ways, never hangs and
// never takes the process down. A stream that breaks (a chunk that is not
// JSON, a connection cut after a chunk) is the model call's failure: it is
// retried once on its channel, the part already shown is withdrawn with a
// round_discard, and the run finishes with the good reply, whose text is the
// only one in history. A reply that arrived whole with a tool call whose
// arguments are not JSON is handed to the tool as it came: the tool answers
// with an error result, the result is sent back to the model, and the run
// goes on until the model finishes it. Multi-byte text over several chunks
// or in one chunk of 2 MB arrives whole. The retry wait is built out
// (instantServer).
func TestBadUpstreamStreams(t *testing.T) {
	t.Parallel()
	bin, err := instantServer()
	if err != nil {
		t.Fatal(err)
	}
	const mixed = "héllo wörld 日本語"
	big := strings.Repeat("x", 2<<20)
	retried := []struct {
		name string
		bad  fakeoai.Reply
	}{
		{"a chunk that is not JSON", fakeoai.Reply{Content: []string{"par", "tial"}, Inject: fakeoai.MalformedChunk, InjectBefore: 1}},
		{"a connection cut after a chunk", fakeoai.Reply{Content: []string{"par", "tial", "ly"}, CutAfter: 1}},
	}
	for _, c := range retried {
		t.Run(c.name, func(t *testing.T) {
			up := fakeoai.New(t, c.bad, fakeoai.Text("good"))
			s := startServerBin(t, bin, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"))
			adm := s.newTree(s.configure(up), "hello")
			es := s.follow(adm, "").toEnd(t)
			if got := strings.Join(modelNotices(t, es), " "); got != "retry:e2e:1" {
				t.Fatalf("notices %q, want one retry", got)
			}
			if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "good" {
				t.Fatalf("the run ended with %s, text %q: %s", end.Raw, text(es), types(es))
			}
			if n := chatCalls(up); n != 2 {
				t.Fatalf("upstream calls = %d, want 2: the bad reply and its retry", n)
			}
			if got := texts(s.history(adm.Branch)); got != "hello|good" {
				t.Fatalf("history = %q, want nothing of the broken reply", got)
			}
		})
	}

	t.Run("tool arguments that are not JSON", func(t *testing.T) {
		up := fakeoai.New(t,
			fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_bad", Name: "TodoWrite", Arguments: `{"todos": [oops`}}},
			fakeoai.Text("the tool call failed"))
		s := startServerBin(t, bin, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"))
		adm := s.newTree(s.configure(up, "todo"), "hello")
		es := s.follow(adm, "").toEnd(t)
		if n := strings.Count(types(es), "TOOL_CALL_RESULT"); n != 1 {
			t.Fatalf("TOOL_CALL_RESULT x%d, want exactly one: %s", n, types(es))
		}
		if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "the tool call failed" {
			t.Fatalf("the run ended with %s, text %q: %s", end.Raw, text(es), types(es))
		}
		if got := strings.Join(modelNotices(t, es), " "); got != "" {
			t.Fatalf("notices %q: the tool's failure is a result, not a model retry", got)
		}
		calls := up.ChatRequests()
		if len(calls) != 2 {
			t.Fatalf("upstream calls = %d, want 2: the call and the reply after its result", len(calls))
		}
		const toolErr = "tools: arguments must be a JSON object"
		if !strings.Contains(string(calls[1].Body), toolErr) {
			t.Fatalf("the second call does not carry the tool result: %s", calls[1].Body)
		}
		h := s.history(adm.Branch)
		if got := roles(h); len(h) != 4 || got != "user assistant tool assistant" {
			t.Fatalf("history roles %q (%d entries)", got, len(h))
		}
		if got, want := h[2].text(), `{"error":"`+toolErr+`"}`; got != want {
			t.Fatalf("the tool result %q, want %q", got, want)
		}
		if got := h[3].text(); got != "the tool call failed" {
			t.Fatalf("the model's last reply %q", got)
		}
		oneResultPerCall(t, s, "the tool error", "main", adm.Branch)
		if got := s.latest(t, adm.Branch); got != "succeeded" {
			t.Fatalf("list says the run %q, want succeeded", got)
		}
	})

	whole := []struct {
		name string
		bad  fakeoai.Reply
		want string
	}{
		{"multi-byte text over several chunks", fakeoai.Reply{Content: strings.SplitAfter(mixed, " ")}, mixed},
		{"one chunk of 2 MB", fakeoai.Reply{Content: []string{big}}, big},
	}
	for _, c := range whole {
		t.Run(c.name, func(t *testing.T) {
			up := fakeoai.New(t, c.bad)
			s := startServerBin(t, bin, "server", sqliteEngine.dsn(t), filepath.Join(t.TempDir(), "state"))
			adm := s.newTree(s.configure(up), "hello")
			es := s.follow(adm, "").toEnd(t)
			if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != c.want {
				t.Fatalf("the run ended with %.200s, text of %d bytes, want %d", end.Raw, len(text(es)), len(c.want))
			}
			if got := strings.Join(modelNotices(t, es), " "); got != "" || chatCalls(up) != 1 {
				t.Fatalf("notices %q, %d calls: a whole reply is neither retried nor asked again", got, chatCalls(up))
			}
			if got := texts(s.history(adm.Branch)); got != "hello|"+c.want {
				t.Fatalf("history holds %d bytes, want the reply whole (%d)", len(got), len("hello|"+c.want))
			}
		})
	}
}
