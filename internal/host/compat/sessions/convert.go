package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Old message.extra keys the history read.
const (
	extraMessageUID = "_message_uid"
	extraDisplay    = "_display"
	extraContinues  = "_continues_run"
	extraIncomplete = "_incomplete"
	extraSuperseded = "_superseded"
	extraReasoning  = "_reasoning_ms"
)

// deliveredPrefix starts the ClientID of a node an inbox delivery wrote
// (kit.DeliveredUID).
const deliveredPrefix = "inbox_"

// converter turns one request's rows into old messages; it resolves each
// agent and the model catalog once.
type converter struct {
	d       *deps
	p       kernel.Principal
	names   map[string]string
	catalog []modelapp.ModelEntry
	listed  bool
	// callModel is the model of the reply that made each call seen so far:
	// a result is shown under it, as the old history did.
	callModel map[string]string
}

func (d *deps) converter(p kernel.Principal) *converter {
	return &converter{d: d, p: p, names: map[string]string{}, callModel: map[string]string{}}
}

func (c *converter) messages(ctx context.Context, rows []convdomain.Row) ([]message, error) {
	out := make([]message, 0, len(rows))
	for _, row := range rows {
		m, err := c.message(ctx, row)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (c *converter) message(ctx context.Context, row convdomain.Row) (message, error) {
	n, err := msg.FromWire(c.d.registry, row.Node.Public())
	if err != nil {
		return message{}, err
	}
	m := n.Msg
	delete(m.Extra, msg.OriginKey)
	if row.Node.Role == wire.RoleAssistant {
		oldBody(m)
	}
	c.signImages(ctx, m)
	out := message{StartsBranch: row.StartsBranch, Message: m, ID: row.No, Mode: row.Node.Origin.Mode,
		Session: string(row.Branch), Branch: switcher(row.Siblings), CreatedAt: row.At}
	if row.ParentNo != 0 {
		out.ParentID = &row.ParentNo
	}
	if u, fr := row.Node.Usage, row.Node.FinishReason; u != nil || fr != "" {
		out.ResponseMeta = &responseMeta{FinishReason: fr}
		if u != nil {
			us := kit.UsageOf(*u)
			out.ResponseMeta.Usage = &us
		}
	}
	if row.Node.Role == wire.RoleAssistant && row.Node.Origin.Model != "" {
		setExtra(m, "_speaker_model", c.model(ctx, row.Node.Origin.Model))
	}
	if row.Node.Origin.Run != "" {
		setExtra(m, "_reply_run", string(row.Node.Origin.Run))
	}
	if row.Node.Timing.Body.Start != 0 || len(row.Node.Timing.Tools) > 0 {
		setExtra(m, "_content_timing", row.Node.Timing)
	}
	if len(row.Node.Display) > 0 {
		setExtra(m, extraDisplay, json.RawMessage(row.Node.Display))
	}
	if row.Node.ContinuesRun {
		setExtra(m, extraContinues, true)
	}
	if row.Node.Superseded {
		setExtra(m, extraSuperseded, true)
	}
	if row.Node.Incomplete {
		setExtra(m, extraIncomplete, true)
	}
	if ms := row.Node.ReasoningMs; ms > 0 {
		setExtra(m, extraReasoning, ms)
	}
	// An assistant node and a delivered input carry the run's model; a
	// reply names the upstream model that served it, as the old reply's
	// model column did, when it recorded one.
	out.Model = row.Node.Origin.Upstream
	if out.Model == "" {
		out.Model = c.model(ctx, row.Node.Origin.Model)
	}
	switch row.Node.Role {
	case wire.RoleAssistant:
		for _, p := range row.Node.Parts {
			if call, ok := p.(wire.ToolCall); ok {
				c.callModel[call.CallID] = out.Model
			}
		}
		if !msg.IsUnnamedReply(row.Node.ID) {
			setExtra(m, extraMessageUID, string(row.Node.ID))
		}
	case wire.RoleUser:
		c.userTags(ctx, m, row)
	case wire.RoleTool:
		// Only an imported result has a uid, the one the old history
		// showed: a run's own result has none, and the client keys it by
		// its place. A result with no model of its own is shown under the
		// model of the reply that made the call, as the old history did.
		if row.Node.ClientID != "" {
			setExtra(m, extraMessageUID, row.Node.ClientID)
		}
		if r, ok := row.Node.Result(); ok && out.Model == "" {
			out.Model = c.callModel[r.CallID]
		}
	}
	out.AgentID, out.AgentName = c.agent(ctx, row.Node.Origin)
	return out, nil
}

// oldBody gives a reply held as output parts the content and thinking
// the old history wrote beside them (the old stream kept both): its text
// parts joined and its unsigned thinking joined, so an old client, which
// reads those two, shows them. A reply with an image keeps its parts
// alone, as the old image rounds did.
func oldBody(m *msg.Message) {
	if len(m.AssistantGenMultiContent) == 0 || m.Content != "" || m.ReasoningContent != "" {
		return
	}
	var text, thought strings.Builder
	for _, p := range m.AssistantGenMultiContent {
		switch {
		case p.Image != nil:
			return
		case p.Type == "text":
			text.WriteString(p.Text)
		case p.Reasoning != nil && p.Reasoning.Signature == "":
			thought.WriteString(p.Reasoning.Text)
		}
	}
	m.Content, m.ReasoningContent = text.String(), thought.String()
}

// userTags are the extra keys the old user message carried: the client's
// message id, or for an inbox delivery the tags kit.QueuedMessage writes.
func (c *converter) userTags(ctx context.Context, m *msg.Message, row convdomain.Row) {
	id := row.Node.ClientID
	if id == "" {
		return
	}
	setExtra(m, extraMessageUID, id)
	seq, err := strconv.ParseInt(strings.TrimPrefix(id, deliveredPrefix), 10, 64)
	if !strings.HasPrefix(id, deliveredPrefix) || err != nil {
		return
	}
	it, err := c.d.items.Do(ctx, c.p, row.Ref.Branch, inboxdomain.Seq(seq))
	if err != nil {
		c.d.log.WarnContext(ctx, "compat/sessions: delivered item", "branch", row.Ref.Branch, "seq", seq, "err", err)
		return
	}
	kind := kindUserMessage
	if it.Kind() == inboxdomain.TaskNotice {
		kind = kindTaskNotification
	}
	for k, v := range kit.QueuedMessage(seq, kind, string(it.Key()), "", true).Extra {
		setExtra(m, k, v)
	}
}

// The old kinds of a delivered item.
const (
	kindUserMessage      = "user_message"
	kindTaskNotification = "task_notification"
)

// agent is the old agent_id and agent_name of a message: a saved agent's
// id with its name read now, so a rename shows and a deleted agent's name
// is empty (conversation row 56). A built-in agent has neither. An
// imported reply of an agent the owner does not have shows the name it
// recorded.
func (c *converter) agent(ctx context.Context, o wire.Origin) (string, string) {
	id := agentdomain.PresetID(o.Agent)
	if id == "" || agentdomain.IsBuiltinID(id) {
		return "", ""
	}
	if o.AgentName != "" {
		return o.Agent, o.AgentName
	}
	name, ok := c.names[o.Agent]
	if !ok {
		v, err := c.d.presets.Do(ctx, c.p, id)
		if err != nil && !errors.Is(err, agentdomain.ErrPresetNotFound) {
			c.d.log.WarnContext(ctx, "compat/sessions: agent name", "agent", id, "err", err)
		}
		name = v.Spec.Name
		c.names[o.Agent] = name
	}
	return o.Agent, name
}

// model names a model by its catalog name, an unknown one by its id, as
// RUN_STARTED names it.
func (c *converter) model(ctx context.Context, id string) string {
	if id == "" {
		return ""
	}
	if !c.listed {
		var err error
		if c.catalog, err = c.d.models.List(ctx, c.p.Owner); err != nil {
			c.d.log.WarnContext(ctx, "compat/sessions: model list", "err", err)
		}
		c.listed = true
	}
	if e := modelapp.FindModel(c.catalog, id); e != nil {
		return e.Name
	}
	return id
}

func setExtra(m *msg.Message, k string, v any) {
	if m.Extra == nil {
		m.Extra = map[string]any{}
	}
	m.Extra[k] = v
}
