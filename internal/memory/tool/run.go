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

// runTool is one memories_* tool of a run. It acts only when the deployment
// enables dedicated memory tools and the run owner's memory switch is on;
// otherwise it tells the caller memory is off.
type runTool struct {
	s   spec
	svc *app.Service
}

// RunTools are the memories_* tools for runs, over svc.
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
	return tool.Traits{Idempotent: idem, Yieldable: tool.No, ConcurrentSafe: t.s.concurrent, Group: Group}
}

func (t runTool) Info(context.Context) (*schema.ToolInfo, error) { return info(t.s) }

func (t runTool) InvokableRun(ctx context.Context, raw string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	allowed, err := t.svc.ToolsAllowed(ctx, sc.Owner)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", app.ErrOff
	}
	return Run(ctx, t.svc.Backend(sc.Owner), t.s.name, raw)
}
