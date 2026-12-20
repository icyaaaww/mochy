package app

import (
	"github.com/cloudwego/eino/schema"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// createdWorld is a call's world that knows whether its first operation
// made it (environment's CallWorld).
type createdWorld interface {
	Created() *envapp.Created
}

// noteCreated adds the old "Environment auto-created" note to o when the
// call's first operation made its sandbox world: above exec_command's
// result, after a file tool's. Other tools, error results and deferred
// calls are left as they are, as the old tools noted only their own
// successful output.
func noteCreated(name tool.ToolName, w execenv.World, o toolrt.Outcome) toolrt.Outcome {
	cw, ok := w.(createdWorld)
	if !ok || o.Result == nil || o.IsError || o.Deferred != nil {
		return o
	}
	c := cw.Created()
	if c == nil {
		return o
	}
	env := domain.CreatedEnv{ID: c.ID, WorkDir: c.WorkDir, Image: c.Image}
	var before, after string
	switch name {
	case ToolExecCommand:
		before = domain.CreatedExecNote(env)
	case ToolGlob, ToolTree, ToolGrep, ToolReadFile, ToolWriteFile, ToolDeleteFile, ToolEditFile:
		after = domain.CreatedNote(env)
	default:
		return o
	}
	parts := make([]schema.ToolOutputPart, 0, len(o.Result.Parts))
	noted := false
	for _, p := range o.Result.Parts {
		if p.Type == schema.ToolPartTypeText && !noted {
			p.Text, noted = before+p.Text+after, true
		}
		parts = append(parts, p)
	}
	if !noted {
		parts = append([]schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: before + after}}, parts...)
	}
	r := *o.Result
	r.Parts = parts
	o.Result = &r
	return o
}
