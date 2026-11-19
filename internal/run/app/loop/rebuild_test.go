package loop_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
)

var errGiveUp = errors.New("process gave the attempt up")

// reminders contributes one hidden reminder naming the run to its first
// claim, as the todo reminder does; it sets no id or origin.
type reminders struct{}

func (reminders) Contribute(_ context.Context, r inject.Req) ([]wire.Node, error) {
	if !r.FirstOfRun {
		return nil, nil
	}
	return []wire.Node{{Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "reminder " + string(r.Run)}}}}, nil
}

// render is a request as role:text tokens, calls as +id.
func render(in []*schema.Message) []string {
	out := make([]string, len(in))
	for i, m := range in {
		s := string(m.Role) + ":" + m.Content
		for _, c := range m.ToolCalls {
			s += "+" + c.ID
		}
		out[i] = s
	}
	return out
}

// Rebuild contract (code:execution#33): an attempt dropped before its next
// model call is rebuilt from the store by another, whose next request is
// the one the dropped attempt sent, byte for byte: system instruction,
// the run's reminder as its lead, history, and the change notice once.
func TestRebuildSendsTheSameRequest(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		ctx, cancel := context.WithCancelCause(context.Background())
		h := newHarness(t,
			turn{calls: []schema.ToolCall{call("c1", "Read", `{}`)}},
			turn{calls: []schema.ToolCall{call("c2", "Other", `{}`)}},
			turn{calls: []schema.ToolCall{call("c3", "Other", `{}`)}},
			turn{hook: func() { cancel(errGiveUp) }, err: errInfra})
		h.system, h.contrib = "be brief", []inject.Contributor{reminders{}}
		h.mem.AddInput("go", 1)
		newFileFakes(h)
		h.ports = func(p *app.Ports) { p.Files = &fakeChanges{} }
		if _, err := h.drive(ctx, false); !errors.Is(err, errGiveUp) {
			t.Fatalf("first attempt: %v", err)
		}
		want := withoutEinoIDs(h.model.input(3))
		h.model.turns = []turn{{text: "done", stop: "stop"}}
		h.mustDrive(app.Ended)
		got := withoutEinoIDs(h.model.input(4))
		wj, _ := json.Marshal(want)
		gj, _ := json.Marshal(got)
		if string(wj) != string(gj) {
			t.Fatalf("rebuilt request\n  %s\nwant\n  %s", gj, wj)
		}
		r := render(got)
		if r[0] != "system:be brief" || r[1] != "user:reminder r1" || r[2] != "user:hello" {
			t.Fatalf("request does not lead with the run's reminder: %v", r)
		}
		notices := 0
		for _, m := range got {
			if strings.HasPrefix(m.Content, app.FileNoticeHeading) {
				notices++
			}
		}
		if notices != 1 {
			t.Fatalf("request holds %d notices: %v", notices, r)
		}
	})
}

// A run's reminder leads only that run's requests: a later run on the
// branch sees its own and never the earlier one.
func TestAnotherRunDoesNotSeeTheReminder(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{text: "one", stop: "stop"}, turn{text: "two", stop: "stop"})
		h.contrib = []inject.Contributor{reminders{}}
		h.mem.AddInput("go", 1)
		h.mustDrive(app.Ended)
		h.mem.AddInput("again", 2)
		if _, err := h.driveRun(context.Background(), "r2", false); err != nil {
			t.Fatal(err)
		}
		want := []string{"user:reminder r2", "user:hello", "user:go", "assistant:one", "user:again"}
		if got := render(h.model.input(1)); !slices.Equal(got, want) {
			t.Fatalf("second run's request %v, want %v", got, want)
		}
	})
}

// Port of TestConsumeStreaming_SkipsTrailingEmptyAssistant (code:chat#84):
// an assistant with nothing in it is not committed and the turn ends.
func TestSkipsTrailingEmptyAssistant(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{calls: []schema.ToolCall{call("c1", "read", "{}")}}, turn{stop: "stop"})
		h.tool("read", idem, reply("file"))
		res := h.mustDrive(app.Ended)
		want := []string{"user:hello", "assistant:", "tool:file"}
		if got := h.roles(); !slices.Equal(got, want) || res.Outcome.Kind != domain.OutcomeDone || h.model.calls() != 2 {
			t.Fatalf("history %v, outcome %+v, model calls %d", got, res.Outcome, h.model.calls())
		}
	})
}

// Port of TestConsumeStreaming_KeepsToolCallOnlyAssistant.
func TestKeepsToolCallOnlyAssistant(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{calls: []schema.ToolCall{call("c1", "read", "{}")}}, turn{text: "ok", stop: "stop"})
		h.tool("read", idem, reply("file"))
		h.mustDrive(app.Ended)
		if a := h.assistant(1); a.Msg.Content != "" || len(a.Msg.ToolCalls) != 1 || a.Meta.Incomplete {
			t.Fatalf("committed %+v", a.Msg)
		}
	})
}

// Port of TestContinueRegeneratesTruncatedRound (chat row 35): a continue
// run does not show the model the cut round; a reply to it keeps its text.
func TestContinueRegeneratesTruncatedRound(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		cut := msg.Node{ID: "a1", Meta: msg.NodeMeta{Kind: wire.RoleAssistant, Origin: wire.Origin{Run: "r1"}, Incomplete: true},
			Msg: schema.AssistantMessage("half", []schema.ToolCall{call("c1", "read", `{"pa`)})}
		cut.Msg.ReasoningContent = "a thought"
		end := msg.Node{ID: "t1", Meta: msg.NodeMeta{Kind: wire.RoleTool, Origin: wire.Origin{Run: "r1"}, IsError: true},
			Msg: schema.ToolMessage(domain.TextInterrupted, "c1", schema.WithToolName("read"))}
		for _, tt := range []struct {
			name  string
			input string
			want  []string
		}{
			{"continue drops it", "", []string{"user:hello"}},
			{"a reply keeps its text", "go on", []string{"user:hello", "assistant:half", "user:go on"}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				h := newHarness(t, turn{text: "full", stop: "stop"})
				h.mem.Seed(cut, end)
				if tt.input != "" {
					h.mem.AddInput(tt.input, 3)
				}
				if _, err := h.driveRun(context.Background(), kernel.RunID("r2"), false); err != nil {
					t.Fatal(err)
				}
				in := h.model.input(0)
				if got := render(in); !slices.Equal(got, tt.want) {
					t.Fatalf("request %v, want %v", got, tt.want)
				}
				for _, m := range in {
					if m.Role == schema.Assistant && (m.ReasoningContent != "" || len(m.ToolCalls) > 0) {
						t.Fatalf("the cut round kept more than its text: %+v", m)
					}
				}
			})
		}
	})
}

// withoutEinoIDs drops the message id eino's agent stamps on the messages
// it keeps in its state: history stores no Extra it has no codec for, so
// a rebuilt request never carries it, and no provider sends it upstream.
func withoutEinoIDs(ms []*schema.Message) []*schema.Message {
	out := make([]*schema.Message, len(ms))
	for i, m := range ms {
		c := *m
		if len(c.Extra) > 0 {
			c.Extra = maps.Clone(c.Extra)
			delete(c.Extra, "_eino_msg_id")
			if len(c.Extra) == 0 {
				c.Extra = nil
			}
		}
		out[i] = &c
	}
	return out
}

// instructions are an Instructor's text, counting its calls.
type instructions struct{ calls *atomic.Int32 }

func (i instructions) Instructions(context.Context, inject.Req) ([]string, error) {
	i.calls.Add(1)
	return []string{"memory one", "memory two"}, nil
}

// An Instructor's text goes to every request of every attempt as system
// messages after the run's instructions and ahead of the history, and is
// never written to history; a rebuilt attempt sends it again.
func TestInstructionsLeadEveryRequestUnstored(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		ctx, cancel := context.WithCancelCause(context.Background())
		h := newHarness(t, turn{calls: []schema.ToolCall{call("c1", "Other", `{}`)}}, turn{hook: func() { cancel(errGiveUp) }, err: errInfra})
		var calls atomic.Int32
		h.system, h.instr = "be brief", []inject.Instructor{instructions{&calls}}
		h.mem.AddInput("go", 1)
		if _, err := h.drive(ctx, false); !errors.Is(err, errGiveUp) {
			t.Fatalf("first attempt: %v", err)
		}
		h.model.turns = []turn{{text: "done", stop: "stop"}}
		h.mustDrive(app.Ended)
		for i := range h.model.calls() {
			r := render(h.model.input(i))
			if len(r) < 4 || r[0] != "system:be brief" || r[1] != "system:memory one" || r[2] != "system:memory two" || !strings.HasPrefix(r[3], "user:") {
				t.Fatalf("request %d: %v", i, r)
			}
		}
		if calls.Load() != 2 {
			t.Fatalf("instructor asked %d times, want once an attempt", calls.Load())
		}
		hist, err := h.mem.d.Stores.Conversation.ReadMessages(context.Background(), "b1")
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range messagesOf(t, hist) {
			if strings.Contains(n.Msg.Content, "memory one") {
				t.Fatal("the instructions were written to history")
			}
		}
	})
}
