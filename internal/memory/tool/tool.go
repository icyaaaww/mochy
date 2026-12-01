// Package tool is memory's tool entry: the four memories_* tools over a
// memory root, as eino tools for the consolidation agent and as run tools
// gated by the owner's memory setting, and the agent's write_file.
package tool

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"

	"github.com/mochyai/mochy/internal/memory/domain"
	coretool "github.com/mochyai/mochy/internal/tool"
)

// Group is the tool group of the memories_* tools.
const Group = "memories"

// The tool names are the ones the old system sent upstream in place of its
// internal memories.* names: most providers reject a dot in a function
// name, and so does the tool name rule.
const (
	List    = "memories_list"
	Read    = "memories_read"
	Search  = "memories_search"
	AddNote = "memories_add_ad_hoc_note"
	Write   = "write_file"
)

type spec struct {
	name, desc, schema string
	concurrent         coretool.Tri
}

var specs = func() []spec {
	nullableString := `{"type":["string","null"]}`
	positive := `{"type":["integer","null"],"minimum":1}`
	props := func(p, required string) string {
		return `{"type":"object","properties":{` + p + `},"required":[` + required + `],"additionalProperties":false}`
	}
	matchMode := `{"anyOf":[{"type":"null"},{"type":"object","properties":{"type":{"const":"any"}},"required":["type"]},{"type":"object","properties":{"type":{"const":"all_on_same_line"}},"required":["type"]},{"type":"object","properties":{"type":{"const":"all_within_lines"},"line_count":{"type":"integer","minimum":1}},"required":["type","line_count"]}]}`
	return []spec{
		{List, "List immediate files and directories under a path in the Codex memories store.", props(`"path":`+nullableString+`,"cursor":`+nullableString+`,"max_results":`+positive, ""), coretool.Yes},
		{Read, "Read a Codex memory file by relative path, optionally starting at a 1-indexed line offset and limiting the number of lines returned.", props(`"path":{"type":"string"},"line_offset":`+positive+`,"max_lines":`+positive, `"path"`), coretool.Yes},
		{Search, "Search Codex memory files for substring matches, optionally normalizing separators or requiring all query substrings on the same line or within a line window.", props(`"queries":{"type":"array","items":{"type":"string"},"minItems":1},"match_mode":`+matchMode+`,"path":`+nullableString+`,"cursor":`+nullableString+`,"context_lines":{"type":["integer","null"],"minimum":0},"case_sensitive":{"type":["boolean","null"]},"normalized":{"type":["boolean","null"]},"max_results":`+positive, `"queries"`), coretool.Yes},
		{AddNote, "Create one append-only ad-hoc memory note after the user explicitly asks Codex to remember, forget, or update something.", props(`"filename":{"type":"string","minLength":24,"maxLength":128,"pattern":"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}-[a-z0-9][a-z0-9-]{0,79}[.]md$"},"note":{"type":"string","minLength":1}`, `"filename","note"`), coretool.No},
	}
}()

func info(s spec) (*schema.ToolInfo, error) {
	params := &jsonschema.Schema{}
	if err := json.Unmarshal([]byte(s.schema), params); err != nil {
		return nil, err
	}
	return &schema.ToolInfo{Name: s.name, Desc: s.desc, ParamsOneOf: schema.NewParamsOneOfByJSONSchema(params)}, nil
}

// Run runs the memory tool name with raw arguments on b. An argument the
// model got wrong, or a path that is missing, exists or is a directory,
// is a result the model reads; anything else is an error.
func Run(ctx context.Context, b domain.Backend, name, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	var result any
	var err error
	switch name {
	case List:
		var r domain.ListRequest
		if err = domain.DecodeArgs(raw, &r); err == nil {
			result, err = b.List(ctx, r)
		}
	case Read:
		var r domain.ReadRequest
		if err = domain.DecodeArgs(raw, &r, "path"); err == nil {
			result, err = b.Read(ctx, r)
		}
	case Search:
		var r domain.SearchRequest
		if err = domain.DecodeArgs(raw, &r, "queries"); err == nil {
			result, err = b.Search(ctx, r)
		}
	case AddNote:
		var r domain.NoteRequest
		if err = domain.DecodeArgs(raw, &r, "filename", "note"); err == nil {
			err = b.AddNote(ctx, r)
			result = struct{}{}
		}
	}
	if err != nil {
		var in domain.InputError
		if errors.As(err, &in) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrExist) {
			body, _ := json.Marshal(map[string]string{"error": err.Error()}) // strings only
			return string(body), nil
		}
		return "", err
	}
	out, err := json.Marshal(result)
	return string(out), err
}

// agentTool is one memory tool over the consolidation's workspace.
type agentTool struct {
	s spec
	b domain.Backend
}

func (t agentTool) Info(context.Context) (*schema.ToolInfo, error) { return info(t.s) }

func (t agentTool) InvokableRun(ctx context.Context, raw string, _ ...einotool.Option) (string, error) {
	return Run(ctx, t.b, t.s.name, raw)
}

// writeTool is write_file over the workspace.
type writeTool struct{ w *domain.Workspace }

func (writeTool) Info(context.Context) (*schema.ToolInfo, error) {
	return info(spec{
		name:       Write,
		desc:       "Create or replace a file in the memory workspace.",
		schema:     `{"type":"object","properties":{"path":{"type":"string","description":"Path relative to the memory root or an absolute path within it"},"content":{"type":"string"}},"required":["path","content"]}`,
		concurrent: coretool.No,
	})
}

func (t writeTool) InvokableRun(ctx context.Context, raw string, _ ...einotool.Option) (string, error) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return err.Error(), nil
	}
	if err := t.w.Write(ctx, in.Path, []byte(in.Content)); err != nil {
		var bad domain.InputError
		if errors.As(err, &bad) || errors.Is(err, fs.ErrNotExist) {
			return err.Error(), nil
		}
		return "", err
	}
	return "File written.", nil
}

// AgentTools are the consolidation agent's tools: the four memory tools
// over the workspace and write_file. No shell, network or other directory
// is reachable through them.
func AgentTools(w *domain.Workspace) []einotool.BaseTool {
	out := make([]einotool.BaseTool, 0, len(specs)+1)
	for _, s := range specs {
		out = append(out, agentTool{s, domain.Backend{Files: w}})
	}
	return append(out, writeTool{w})
}
