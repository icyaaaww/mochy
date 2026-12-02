package loop

import (
	"fmt"
	"strings"

	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// InputNodeID is the id of the user node an inbox item becomes, so the
// node names the item it came from.
func InputNodeID(id inboxdomain.ItemID) kernel.NodeID { return kernel.NodeID("in-" + string(id)) }

// itemOf is the inbox item a delivered input node came from: a user node
// with a ClientID and an InputNodeID.
func itemOf(n wire.Node) (inboxdomain.ItemID, bool) {
	if n.Role != wire.RoleUser || n.ClientID == "" {
		return "", false
	}
	id, ok := strings.CutPrefix(string(n.ID), "in-")
	return inboxdomain.ItemID(id), ok
}

// OwnNode is a run's own message as its user node: text, then an image
// part per image of c (turnParts). It carries no ClientID: it is the
// client's input, not an inbox delivery.
func OwnNode(id kernel.NodeID, run kernel.RunID, text string, c inboxdomain.Content) (wire.Node, error) {
	parts, err := turnParts(text, c)
	return wire.Node{ID: id, Role: wire.RoleUser, Origin: wire.Origin{Run: run}, Parts: parts}, err
}

// ContextNode is a hidden injection of no run: every run of the branch
// leads its requests with it and no client shows it.
func ContextNode(id kernel.NodeID, text string) wire.Node {
	return wire.Node{ID: id, Role: wire.RoleInjection, Parts: textParts(text)}
}

// DeliveredNodes are the claimed items as the user nodes the model reads,
// in order: a node's ClientID is the id the client knows its item by, a
// task notification carries its task_notification display, and model is
// the run's model, as the old delivery recorded.
func DeliveredNodes(run kernel.RunID, model string, items []inboxdomain.Item) ([]wire.Node, error) {
	out := make([]wire.Node, 0, len(items))
	for _, it := range items {
		n, err := OwnNode(InputNodeID(it.ID()), run, it.ModelText(), it.Content())
		if err != nil {
			return nil, err
		}
		n.ClientID, n.Display = inboxapp.StreamMessageID(it), inboxapp.NoticeDisplay(it)
		n.Origin.Model = model
		out = append(out, n)
	}
	return out, nil
}

func markContinuesRun(nodes []wire.Node) {
	for i := range nodes {
		markContinuesRunNode(&nodes[i])
	}
}

func markContinuesRunNode(n *wire.Node) {
	if n.Role == wire.RoleUser && wire.IsNotice(n.Display) {
		n.ContinuesRun = true
	}
}

// ResultNode is run's result node of call (callID, name): its text, an
// error result when isError.
func ResultNode(id kernel.NodeID, run kernel.RunID, callID, name, text string, isError bool) wire.Node {
	return wire.Node{ID: id, Role: wire.RoleTool, Origin: wire.Origin{Run: run},
		Parts: wire.Parts{wire.ToolResult{CallID: callID, Name: name, Status: statusOf(isError), Content: text}}}
}

func statusOf(isError bool) wire.ToolStatus {
	if isError {
		return wire.ToolError
	}
	return wire.ToolOK
}

// setResult replaces the result of tool node n with f(its result).
func setResult(n *wire.Node, f func(*wire.ToolResult)) {
	r, _ := n.Result()
	f(&r)
	n.Parts[0] = r
}

// textParts is a text as the content of an input node: none when empty.
func textParts(text string) wire.Parts {
	if text == "" {
		return nil
	}
	return wire.Parts{wire.Text{Text: text}}
}

// turnParts is the content of a turn: text, then the images of c in
// order, each stored image ("<mime>;<key>") with the attachment it quotes
// when it quotes one (Content.Quoted). A run's own message and a queued
// turn delivered later both become their node here, so a quote is kept the
// same either way.
func turnParts(text string, c inboxdomain.Content) (wire.Parts, error) {
	parts := textParts(text)
	for i, f := range c.Files {
		mime, key, data, ok := inboxdomain.ParseFile(f)
		if !ok {
			return nil, fmt.Errorf("loop: inbox file %q is not an image", f)
		}
		parts = append(parts, wire.Image{Key: key, Mime: mime, Data: data, QuotedRef: c.Quoted.At(i)})
	}
	return parts, nil
}
