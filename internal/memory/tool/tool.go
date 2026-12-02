// Package tool provides the restricted librarian-only conversation-slice reader
// tool (memory_read_slice). Legacy foreground memories_* tools have been removed
// in favor of general Read/Write/Edit/Glob over the memory root.
package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// ToolReadSlice is the librarian-only restricted conversation slice reader name.
const ToolReadSlice = "memory_read_slice"

var errNoScope = errors.New("memory tool called without a scope")

const sliceSchemaJSON = `{"type":"object","properties":{"branch_id":{"type":"string"},"from_seq":{"type":"integer","minimum":1},"to_seq":{"type":"integer","minimum":0}},"required":["branch_id","from_seq"],"additionalProperties":false}`

type sliceTool struct {
	svc *app.Service
}

// MaintenanceTools returns the internal tools visible strictly to background
// memory maintenance runs (hidden from client tool registries and foreground runs).
func MaintenanceTools(svc *app.Service) []toolrt.Tool {
	return []toolrt.Tool{sliceTool{svc: svc}}
}

func (sliceTool) Traits() tool.Traits {
	return tool.Traits{
		Idempotent:     tool.Yes,
		Yieldable:      tool.No,
		ConcurrentSafe: tool.Yes,
		Group:          toolsdomain.GroupInternal,
	}
}

func (sliceTool) Info(context.Context) (*schema.ToolInfo, error) {
	params := &jsonschema.Schema{}
	if err := json.Unmarshal([]byte(sliceSchemaJSON), params); err != nil {
		return nil, err
	}
	return &schema.ToolInfo{
		Name:        ToolReadSlice,
		Desc:        "Read a redacted physical sequence slice [from_seq, to_seq] from the conversation branch authorized for this memory maintenance run.",
		ParamsOneOf: schema.NewParamsOneOfByJSONSchema(params),
	}, nil
}

func (t sliceTool) InvokableRun(ctx context.Context, raw string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	var args struct {
		BranchID string `json:"branch_id"`
		FromSeq  int64  `json:"from_seq"`
		ToSeq    int64  `json:"to_seq"`
	}
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return "", fmt.Errorf("invalid %s args: %w", ToolReadSlice, err)
	}
	return t.svc.ReadAuthorizedSlice(ctx, sc.Owner, sc.Run, kernel.BranchID(args.BranchID), kernel.Seq(args.FromSeq), kernel.Seq(args.ToSeq))
}
