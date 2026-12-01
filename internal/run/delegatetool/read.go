package delegatetool

import (
	"context"
	"encoding/json"
	"errors"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

type ListSessions struct{ Reads runapp.SessionReads }
type ReadSession struct{ Reads runapp.SessionReads }

func (ListSessions) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "ListSessions", Desc: "List session summaries. Recent mode returns all pinned sessions and prioritizes active sessions among the remaining recent sessions. Use history mode and its cursor for older sessions. Use ReadSession for messages and progress. Quote session titles as written.", ParamsOneOf: toolrt.Params(map[string]*schema.ParameterInfo{
		"mode":   {Type: schema.String, Enum: []string{"recent", "history"}, Desc: "Defaults to recent."},
		"limit":  {Type: schema.Integer, Desc: "Number of sessions (1–50, default 10)."},
		"cursor": {Type: schema.String, Desc: "Pagination cursor from history mode."},
	})}, nil
}

func (ReadSession) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "ReadSession", Desc: "Read a session’s latest state and recent turns without opening it. Use the returned pagination cursor to read older turns.", ParamsOneOf: toolrt.Params(map[string]*schema.ParameterInfo{
		"session_id":            {Type: schema.String, Required: true, Desc: "Session ID to read."},
		"cursor":                {Type: schema.String, Desc: "Cursor for older turns."},
		"turnLimit":             {Type: schema.Integer, Desc: "Number of turns (1–10, default 1)."},
		"includeOutputs":        {Type: schema.Boolean, Desc: "Include tool and command output bodies (default false)."},
		"maxOutputCharsPerItem": {Type: schema.Integer, Desc: "Maximum characters of each output or argument preview (0–20000, default 2000)."},
	})}, nil
}

func (ListSessions) Traits() tool.Traits {
	return tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes, Group: group}
}

func (ReadSession) Traits() tool.Traits { return ListSessions{}.Traits() }
func (t ListSessions) InvokableRun(ctx context.Context, raw string, opts ...einotool.Option) (string, error) {
	var a runapp.ListSessionOptions
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return "", err
	}
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok || sc.Owner == "" {
		return "", errors.New("missing session scope")
	}
	return sessionJSON(t.Reads.List(ctx, sc.Owner, a))
}

func (t ReadSession) InvokableRun(ctx context.Context, raw string, opts ...einotool.Option) (string, error) {
	var a runapp.ReadSessionOptions
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return "", err
	}
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok || sc.Owner == "" {
		return "", errors.New("missing session scope")
	}
	return sessionJSON(t.Reads.Read(ctx, sc.Owner, a))
}

func sessionJSON(v map[string]any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	return string(b), err
}
