package domain

import (
	"github.com/mochyai/mochy/internal/kernel"
)

// The old system's historical shapes, each as its backfill left it.

// TemporaryAgent is the agent id of a run on an unsaved agent; the old
// backfill stored it as agent mode and no agent.
const TemporaryAgent = "temporary"

// AnonymousUser is the user id trees had before auth-off ownership was
// the empty id; the old backfill rewrote it to "", and the reader reads
// it as "".
const AnonymousUser = "anonymous"

// Thinking reads an agent's thinking column as text: NULL or "" is unset;
// the boolean the column held before levels is high or off; a level word
// is kept. A word the new levels refuse is unset, with ok false.
func Thinking(stored *string) (l kernel.ThinkingLevel, ok bool) {
	if stored == nil || *stored == "" {
		return "", true
	}
	switch *stored {
	case "true":
		return kernel.ThinkingHigh, true
	case "false":
		return kernel.ThinkingOff, true
	}
	l, err := kernel.ParseThinkingLevel(*stored)
	if err != nil {
		return "", false
	}
	return l, true
}

// Mode is a message's mode and agent after the old backfills: the
// temporary agent is agent mode with no agent; an assistant message
// written before the column is agent mode when it names an agent, chat
// mode otherwise; any other stored mode is kept.
func Mode(role, mode, agent string) (string, string) {
	if agent == TemporaryAgent {
		return "agent", ""
	}
	if role == "assistant" && mode == "" {
		if agent != "" {
			return "agent", agent
		}
		return "chat", agent
	}
	return mode, agent
}
