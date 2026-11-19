package domain

import "github.com/mochyai/mochy/internal/msg/wire"

// Tail is the last node on a branch path that is not an injection, which
// the user does not see. Empty is set when there is none; Incomplete for
// an assistant turn that did not finish; HasCalls for an assistant turn
// with tool calls.
type Tail struct {
	Role       wire.Role
	Incomplete bool
	HasCalls   bool
	Empty      bool
}

// TailOf is n as a branch tail.
func TailOf(n wire.Node) Tail {
	t := Tail{Role: n.Role, Incomplete: n.Incomplete}
	for _, p := range n.Parts {
		if _, ok := p.(wire.ToolCall); ok {
			t.HasCalls = true
			break
		}
	}
	return t
}

// Ended reports a tail that is a complete, text-only assistant turn: the
// branch ended normally.
func (t Tail) Ended() bool {
	return !t.Empty && t.Role == wire.RoleAssistant && !t.Incomplete && !t.HasCalls
}
