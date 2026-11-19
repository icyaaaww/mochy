package tool

import (
	"context"
	"errors"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

var errNoScope = errors.New("memory tool called without a scope")

// runTool is one memories.* tool of a run. It acts only for a run whose
// recorded memory use gives it the tools, on the run owner's memory root;
// any other run is told memory is off.
type runTool struct {
	s   spec
	svc *app.Service
}

// RunTools are the memories.* tools for runs, over svc.
func RunTools(svc *app.Service) []toolrt.Tool {
	out := make([]toolrt.Tool, 0, len(specs))
	for _, s := range specs {
		out = append(out, runTool{s, svc})
	}
	return out
}

func (t runTool) Traits() tool.Traits {
	idem := tool.Yes
	if t.s.name == AddNote {
		idem = tool.No
	}
	return tool.Traits{Idempotent: idem, Yieldable: tool.No, Group: Group}
}

func (t runTool) Info(context.Context) (*schema.ToolInfo, error) { return info(t.s) }

func (t runTool) InvokableRun(ctx context.Context, raw string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	u, err := t.svc.RunUse(ctx, sc.RootRun)
	if err != nil {
		return "", err
	}
	if !u.Tools {
		return "", app.ErrOff
	}
	return Run(ctx, t.svc.Backend(sc.Owner), t.s.name, raw)
}
