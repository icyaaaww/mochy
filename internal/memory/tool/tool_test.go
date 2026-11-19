package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/memory/domain"
)

const validSummary = "v1\n\n## User Profile\nA user.\n## User preferences\nConcise.\n## General Tips\nCheck sources.\n## What's in Memory\nNo history yet.\n"

func byName(t *testing.T, tools []einotool.BaseTool, name string) einotool.InvokableTool {
	t.Helper()
	for _, c := range tools {
		if info, _ := c.Info(context.Background()); info.Name == name {
			return c.(einotool.InvokableTool)
		}
	}
	t.Fatalf("no tool %s", name)
	return nil
}

// The consolidation agent gets the memory tools over its workspace plus
// write_file. It pages a large diff completely through memories.read,
// names files by the absolute paths its prompt uses, and cannot reach
// .git or anything outside the root.
func TestAgentToolsReuseMemoryTools(t *testing.T) {
	ctx := context.Background()
	var contents strings.Builder
	for i := range 20000 {
		contents.WriteString(strings.Repeat("中文 evidence ", 2) + string(rune('a'+i%26)) + "\n")
	}
	w := domain.NewWorkspace(map[string][]byte{".git/HEAD": []byte("ref: refs/heads/main\n")})
	w.WriteDiff(domain.WorkspaceDiff{Status: "A\tx.md\n", Unified: contents.String()})
	tools := AgentTools(w)
	var names []string
	for _, c := range tools {
		info, err := c.Info(ctx)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, info.Name)
	}
	if strings.Join(names, ",") != "memories.list,memories.read,memories.search,memories.add_ad_hoc_note,write_file" {
		t.Fatalf("tools %v", names)
	}
	read := byName(t, tools, Read)
	diff, _ := w.Read(ctx, domain.DiffFile)
	var collected strings.Builder
	for offset := 1; ; offset += 1000 {
		raw, _ := json.Marshal(map[string]any{"path": domain.WorkspaceRoot + "/" + domain.DiffFile, "line_offset": offset, "max_lines": 1000})
		got, err := read.InvokableRun(ctx, string(raw))
		if err != nil {
			t.Fatal(err)
		}
		var page domain.ReadResponse
		if err := json.Unmarshal([]byte(got), &page); err != nil || page.Content == "" {
			t.Fatal(got, err)
		}
		collected.WriteString(page.Content)
		if !page.Truncated {
			break
		}
	}
	if collected.String() != string(diff) {
		t.Fatalf("read %d bytes, expected %d", collected.Len(), len(diff))
	}
	for _, path := range []string{".git/HEAD", "/etc/passwd", "../outside.md", domain.WorkspaceRoot + "/../x"} {
		raw, _ := json.Marshal(map[string]any{"path": path})
		got, err := read.InvokableRun(ctx, string(raw))
		if err != nil || !strings.Contains(got, `"error"`) {
			t.Fatalf("%s readable: %s %v", path, got, err)
		}
	}
	write := byName(t, tools, Write)
	for _, path := range []string{domain.WorkspaceRoot + "/" + domain.SummaryFile, "rollout_summaries/x.md"} {
		raw, _ := json.Marshal(map[string]any{"path": path, "content": validSummary})
		if got, err := write.InvokableRun(ctx, string(raw)); err != nil || got != "File written." {
			t.Fatal(path, got, err)
		}
	}
	if w.Validate() != nil {
		t.Fatal("the summary written by absolute path is not in the workspace")
	}
	for _, path := range []string{"../escape.md", ".git/config"} {
		raw, _ := json.Marshal(map[string]any{"path": path, "content": "x"})
		if got, _ := write.InvokableRun(ctx, string(raw)); got == "File written." {
			t.Fatal("wrote", path)
		}
	}
}

// failingFiles is a root whose reads fail.
type failingFiles struct{ domain.Files }

func (failingFiles) Read(context.Context, string) ([]byte, error) {
	return nil, errors.New("storage offline")
}

// A wrong argument or a missing file is a result the model reads; a
// storage failure is an error.
func TestMemoryToolInputErrorsAndIOFailures(t *testing.T) {
	ctx := context.Background()
	b := domain.Backend{Files: domain.NewWorkspace(nil)}
	for _, c := range []struct{ name, args string }{
		{List, `{"cursor":"invalid"}`}, {Read, `{"path":"../escape"}`}, {Read, `{"path":"missing.md"}`},
		{Search, `{"queries":[]}`}, {AddNote, `{"filename":"invalid","note":"text"}`}, {List, `{"unknown":true}`},
		{Read, `not json`},
	} {
		got, err := Run(ctx, b, c.name, c.args)
		if err != nil || !strings.Contains(got, `"error"`) {
			t.Errorf("%s %s: %q %v", c.name, c.args, got, err)
		}
	}
	if got, err := Run(ctx, b, AddNote, `{"filename":"2026-10-17T10-00-00-new.md","note":"x"}`); err != nil || got != "{}" {
		t.Fatal(got, err)
	}
	if _, err := Run(ctx, domain.Backend{Files: failingFiles{domain.NewWorkspace(nil)}}, Read, `{"path":"a.md"}`); err == nil {
		t.Fatal("a storage failure became a result")
	}
}

// toolRecoveryModel reads a missing file, then answers from the error.
type toolRecoveryModel struct{ calls int }

func (m *toolRecoveryModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m *toolRecoveryModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.calls++
	if m.calls == 1 {
		return &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "missing", Function: schema.FunctionCall{Name: Read, Arguments: `{"path":"missing.md"}`}}}}, nil
	}
	last := input[len(input)-1]
	if last.Role != schema.Tool || last.ToolCallID != "missing" || !strings.Contains(last.Content, "error") {
		return nil, errors.New("missing recoverable tool result")
	}
	return schema.AssistantMessage("The memory file does not exist.", nil), nil
}

func (m *toolRecoveryModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, input, opts...)
	return schema.StreamReaderFromArray([]*schema.Message{msg}), err
}

func TestMissingMemoryFileDoesNotEndAgentRun(t *testing.T) {
	raw := &toolRecoveryModel{}
	cfg := &adk.ChatModelAgentConfig{Name: "memory_test", Description: "memory test", Model: raw}
	cfg.ToolsConfig.Tools = AgentTools(domain.NewWorkspace(nil))
	agent, err := adk.NewChatModelAgent(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	it := agent.Run(context.Background(), &adk.AgentInput{Messages: []*schema.Message{schema.UserMessage("Read memory")}})
	for {
		ev, ok := it.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			t.Fatal(ev.Err)
		}
	}
	if raw.calls != 2 {
		t.Fatal("agent did not continue after a missing file", raw.calls)
	}
}

// Parallel tool calls from one consolidation turn share a workspace safely:
// deep write_file paths, concurrent same-name ad-hoc notes (where only one
// creation wins and the rest report an existing file), and concurrent read,
// list and search calls complete without races or panics.
func TestAgentToolsConcurrentWorkspaceAccess(t *testing.T) {
	ctx := context.Background()
	seed := []byte("seed evidence line\n")
	w := domain.NewWorkspace(map[string][]byte{
		domain.SummaryFile:          []byte(validSummary),
		"rollout_summaries/seed.md": seed,
	})
	seed[0] = 'X'
	node, err := compose.NewToolNode(ctx, &compose.ToolsNodeConfig{Tools: AgentTools(w)})
	if err != nil {
		t.Fatal(err)
	}
	const (
		total    = 64
		writes   = 24
		notes    = 16
		reads    = 8
		lists    = 8
		noteFile = "2026-10-17T10-00-00-shared.md"
	)
	calls := make([]schema.ToolCall, 0, total)
	for i := range total {
		var name, args string
		switch {
		case i < writes:
			name = Write
			args = fmt.Sprintf(`{"path":"deep/dir%d/sub%d/file%d.md","content":"evidence %d\n"}`, i%6, i, i, i)
		case i < writes+notes:
			name = AddNote
			args = fmt.Sprintf(`{"filename":%q,"note":"note %d\n"}`, noteFile, i)
		case i < writes+notes+reads:
			name = Read
			path := domain.SummaryFile
			if i%2 == 1 {
				path = "rollout_summaries/seed.md"
			}
			args = fmt.Sprintf(`{"path":%q}`, path)
		case i < writes+notes+reads+lists:
			name = List
			switch i % 3 {
			case 0:
				args = `{}`
			case 1:
				args = `{"path":"rollout_summaries"}`
			default:
				args = fmt.Sprintf(`{"path":%q}`, domain.NotesDir)
			}
		default:
			name = Search
			args = `{"queries":["evidence","Concise"]}`
		}
		calls = append(calls, schema.ToolCall{
			ID:       fmt.Sprintf("call-%d", i),
			Function: schema.FunctionCall{Name: name, Arguments: args},
		})
	}
	msgs, err := node.Invoke(ctx, &schema.Message{Role: schema.Assistant, ToolCalls: calls})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != total {
		t.Fatalf("got %d tool messages, want %d", len(msgs), total)
	}
	byID := make(map[string]string, len(msgs))
	for _, m := range msgs {
		byID[m.ToolCallID] = m.Content
	}
	created, existed := 0, 0
	for i := range total {
		got, ok := byID[fmt.Sprintf("call-%d", i)]
		if !ok {
			t.Fatalf("missing result for call-%d", i)
		}
		switch {
		case i < writes:
			if got != "File written." {
				t.Fatalf("write call-%d: %q", i, got)
			}
		case i < writes+notes:
			switch {
			case got == "{}":
				created++
			case strings.Contains(got, `"error"`) && strings.Contains(got, "exists"):
				existed++
			default:
				t.Fatalf("add_ad_hoc_note call-%d: %q", i, got)
			}
		default:
			if strings.Contains(got, `"error"`) {
				t.Fatalf("read/list/search call-%d failed: %s", i, got)
			}
		}
	}
	if created != 1 || existed != notes-1 {
		t.Fatalf("same-name note results: created=%d existed=%d, want 1 and %d", created, existed, notes-1)
	}
	files := w.Files()
	for i := range writes {
		p := fmt.Sprintf("deep/dir%d/sub%d/file%d.md", i%6, i, i)
		if want := fmt.Sprintf("evidence %d\n", i); string(files[p]) != want {
			t.Fatalf("%s = %q, want %q", p, files[p], want)
		}
	}
	if len(files[domain.NotesDir+"/"+noteFile]) == 0 {
		t.Fatal("winning note missing from workspace")
	}
	files["rollout_summaries/seed.md"][0] = 'Z'
	gotSeed, err := w.Read(ctx, "rollout_summaries/seed.md")
	if err != nil || string(gotSeed) != "seed evidence line\n" {
		t.Fatalf("seed = %q %v, want unmodified copy", gotSeed, err)
	}
	gotSeed[0] = 'Y'
	if again, _ := w.Read(ctx, "rollout_summaries/seed.md"); string(again) != "seed evidence line\n" {
		t.Fatalf("mutating Read slice changed workspace: %q", again)
	}
}
