// Package tool is the monitor's agent tools: Monitor creates one,
// MonitorList lists the conversation's, MonitorOutput reads a stream's
// output, and Stopper is TaskStop's way to stop one. The monitor use cases' results are turned into tool results
// here.
package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

var (
	errNoScope = errors.New("monitor tool called without a scope")
	errNoLease = errors.New("monitor tool called without the run's lease; nothing was created")
)

// Tools are Monitor, MonitorList and MonitorOutput on svc.
func Tools(svc *app.Service) []toolrt.Tool {
	return []toolrt.Tool{monitorTool{svc: svc}, listTool{svc: svc}, outputTool{svc: svc}}
}

// monitorTool creates a monitor. It needs no environment by its traits: a
// monitor without a command runs nowhere, so only one with a command asks
// for the call's world, which the create resolves and pins. Its
// CompatVersion moved to 2 when a command alone became a stream, and to 3
// when cron came.
type monitorTool struct{ svc *app.Service }

func (monitorTool) Traits() tool.Traits {
	return tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes,
		Group: toolsapp.GroupShell, NoSpill: true, CompatVersion: 3}
}

func (monitorTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: toolsdomain.ToolMonitor, Desc: monitorDescription,
		ParamsOneOf: toolrt.Params(map[string]*schema.ParameterInfo{
			"description": {Type: schema.String, Required: true,
				Desc: "Short label shown with every notice and in the session panel (at most 80 characters)."},
			"prompt": {Type: schema.String, Required: true,
				Desc: "What to do when the monitor fires. It is delivered to you then, possibly days later and after the context was compacted, so make it self-contained."},
			"interval_ms": {Type: schema.Integer,
				Desc: "Check every this many milliseconds. Give at most one of interval_ms, at and cron. At least 60000 with a command; without one, at least 600000, or 60000 with recurring false."},
			"at": {Type: schema.String,
				Desc: "Fire once at this RFC 3339 time with a UTC offset, such as 2026-12-04T15:30:00+08:00. Give at most one of interval_ms, at and cron."},
			"cron": {Type: schema.String,
				Desc: "Fire at the times this five-field cron rule matches on the local clock: minute hour day-of-month month day-of-week, such as \"0 9 * * *\" (every day at 9:00). Give at most one of interval_ms, at and cron."},
			"timezone": {Type: schema.String,
				Desc: "The IANA time zone the cron rule runs in, such as Asia/Shanghai. Only with cron; default the user's time zone, else UTC."},
			"command": {Type: schema.String,
				Desc: "Shell command in the current environment. With interval_ms, at or cron it is a check run once per tick that must exit on its own: empty output means nothing happened, any output wakes you with it. Alone it is a stream: it keeps running, and each line it prints wakes you."},
			"recurring": {Type: schema.Boolean,
				Desc: "Default true. false: an interval or cron monitor ends after its first notice, a stream after its first lines. Not valid with at, which fires once."},
			"expires_in_ms": {Type: schema.Integer,
				Desc: "The monitor ends this many milliseconds after it is created. Default 604800000 (7 days) for interval_ms, at and cron, none for a stream; at most 2592000000 (30 days)."},
		})}, nil
}

func (t monitorTool) InvokableRun(ctx context.Context, raw string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	if sc.Lease == nil {
		return "", errNoLease
	}
	var req domain.Request
	if err := json.Unmarshal([]byte(toolsdomain.CallArgs(raw)), &req); err != nil {
		return "", fmt.Errorf("invalid %s arguments: %w", toolsdomain.ToolMonitor, err)
	}
	m, err := t.svc.Create(ctx, app.CreateInput{Owner: sc.Owner, Branch: sc.Branch, Tree: sc.Tree, Exec: sc.Exec,
		Lease: *sc.Lease, World: sc.World, Request: req})
	if err != nil {
		return "", err
	}
	return jsonText(m.Receipt())
}

// jsonText is v as a tool result.
func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
