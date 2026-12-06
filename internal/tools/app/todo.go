package app

import (
	"context"
	"slices"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// todoWrite takes the whole todo list. Its committed call and result are
// the list's only record: TodoReminder folds them back from history.
func todoWrite() toolrt.Tool {
	item := &schema.ParameterInfo{Type: schema.Object, SubParams: map[string]*schema.ParameterInfo{
		"content": {Type: schema.String, Required: true,
			Desc: "Imperative task description (e.g. 'Run tests')"},
		"status": {Type: schema.String, Required: true, Desc: "Current task state",
			Enum: []string{"pending", "in_progress", "completed"}},
		"activeForm": {Type: schema.String, Required: true,
			Desc: "Present continuous form for the spinner (e.g. 'Running tests')"},
	}}
	return fn{
		info: info(domain.ToolTodoWrite, todoPrompt, map[string]*schema.ParameterInfo{
			"todos": {Type: schema.Array, ElemInfo: item, Desc: "The updated todo list"},
		}, "todos"),
		traits: pure(GroupTodo, tool.Yes, tool.Needs{}),
		run: func(_ context.Context, _ toolrt.Scope, args string) (string, error) {
			var a domain.TodoArgs
			if err := decode(args, &a); err != nil {
				return "", err
			}
			if err := domain.ValidateTodos(a.Todos); err != nil {
				return "", err
			}
			return domain.TodoResultText, nil
		},
	}
}

// TodoReminder is the inject.Contributor that appends a reminder at a run's
// first call boundary for a todo list the model has neither written nor been
// reminded of for domain.TodoReminderTurnTrigger assistant turns, on runs
// whose active tools include TodoWrite.
type TodoReminder struct{}

// NewTodoReminder returns the contributor.
func NewTodoReminder() *TodoReminder { return &TodoReminder{} }

// Contribute returns one reminder node at the start of a run when one is
// due, or none.
func (r *TodoReminder) Contribute(ctx context.Context, req inject.Req) ([]wire.Node, error) {
	if !req.FirstOfRun {
		return nil, nil
	}
	if !slices.Contains(req.Tools, domain.ToolTodoWrite) {
		return nil, nil
	}
	s := r.state(req)
	if !domain.TodoReminderDue(s) {
		return nil, nil
	}
	var text string
	if s.RemindedSinceWrite {
		text = domain.FormatTodoReminderShort()
	} else {
		text = domain.FormatTodoReminder(s.Items)
	}
	return []wire.Node{{Role: wire.RoleInjection,
		Parts: wire.Parts{wire.Text{Text: text}}}}, nil
}

// state folds the run's history, the path the attempt already read.
func (r *TodoReminder) state(req inject.Req) domain.TodoState {
	var f domain.TodoFold
	for _, e := range req.Entries {
		n, ok := e.Entry.(wire.Node)
		if ok && !n.Superseded {
			switch n.Role {
			case wire.RoleInjection:
				if !wire.IsContextEntry(n) {
					txt := soleText(n.Parts)
					switch {
					case domain.IsFullTodoReminderText(txt):
						f.Reminder()
					case domain.IsTodoReminderText(txt):
						f.ShortReminder()
					}
				}
			case wire.RoleAssistant:
				var calls []domain.TodoCall
				for _, p := range n.Parts {
					if c, ok := p.(wire.ToolCall); ok {
						calls = append(calls, domain.TodoCall{ID: c.CallID, Name: c.Name, Args: c.Args})
					}
				}
				f.Assistant(calls)
			case wire.RoleTool:
				if r, ok := n.Result(); ok {
					f.Result(r.CallID, r.Status != wire.ToolOK || domain.IsToolErrorResult(r.Content))
				}
			}
		}
		if req.SegmentUpTo != (wire.NodeRef{}) && e.Ref == req.SegmentUpTo {
			f.Compact()
		}
	}
	return f.State()
}

// soleText is the text of content that is one text part, else "".
func soleText(ps wire.Parts) string {
	if len(ps) != 1 {
		return ""
	}
	t, _ := ps[0].(wire.Text)
	return t.Text
}

var _ inject.Contributor = (*TodoReminder)(nil)
