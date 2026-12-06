package tool

import (
	"context"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

const listDescription = `Lists the monitors of this conversation: the active ones, then those that ended in the last 24 hours. Each has its task_id (stop it with TaskStop), description, schedule ("every …", "at …", "cron … in <zone>", or "stream" for a stream), whether it has a command (a check, or a stream's command), status (active, or why it ended: done, expired, cancelled, check_failing, environment_gone, branch_deleted, exited, failed), how often it fired, the next and the expiry time, and the last check error.

Monitors outlive restarts and context compaction: list them before creating one, so you do not create it twice.`

// listTool is MonitorList: every run has it, so the monitors can be found
// and stopped whatever the run's tool groups.
type listTool struct{ svc *app.Service }

// listBody is MonitorList's result; monitors is never null.
type listBody struct {
	Monitors []domain.Entry `json:"monitors"`
}

func (listTool) Traits() tool.Traits {
	return tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes,
		Group: toolsapp.GroupShell, NoSpill: true, EveryRun: true}
}

func (listTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: toolsdomain.ToolMonitorList, Desc: listDescription,
		ParamsOneOf: toolrt.Params(map[string]*schema.ParameterInfo{})}, nil
}

func (t listTool) InvokableRun(ctx context.Context, _ string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	ms, err := t.svc.List(ctx, domain.Reach{Owner: sc.Owner, Tree: sc.Tree})
	if err != nil {
		return "", err
	}
	body := listBody{Monitors: make([]domain.Entry, 0, len(ms))}
	for _, m := range ms {
		body.Monitors = append(body.Monitors, m.Entry())
	}
	return jsonText(body)
}
