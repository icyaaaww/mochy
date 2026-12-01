package loop

import (
	"strings"

	"github.com/mochyai/mochy/internal/runevent"
)

// FinishClass is what a provider finish reason says about the message.
type FinishClass int

const (
	FinishComplete FinishClass = iota
	// FinishTruncated: the output hit its token limit.
	FinishTruncated
	// FinishWindow: the output was cut because the context window is full.
	FinishWindow
	// FinishStoppedEarly: a filter, safety check or refusal ended it.
	FinishStoppedEarly
)

// ClassifyFinish classifies a finish reason, ignoring case. Only known
// cut-short reasons are incomplete: providers disagree on spelling (Gemini
// ends tool calls with STOP), so empty and unknown values are complete
// (code:chat#8). A protocol whose own cut-short reasons differ maps them
// to these words (the Responses row reports max_output_tokens as length
// and fails on a reason it does not know).
func ClassifyFinish(reason string) FinishClass {
	switch strings.ToLower(reason) {
	case "length", "max_tokens":
		return FinishTruncated
	case "model_context_window_exceeded":
		return FinishWindow
	case "content_filter", "safety", "recitation", "refusal", "blocklist", "prohibited_content", "spii":
		return FinishStoppedEarly
	}
	return FinishComplete
}

// Stop is the stop reason of a round that ended with class c.
func (c FinishClass) Stop() StopReason {
	switch c {
	case FinishTruncated, FinishWindow:
		return StopLength
	case FinishStoppedEarly:
		return StopFiltered
	}
	return StopEndTurn
}

// cutFailure is the failure a round cut short by its finish reason ends
// the run with; ok is false for any other stop.
func cutFailure(s StopReason) (FailureKind, bool) {
	switch s {
	case StopLength:
		return runevent.FailureOutputTruncated, true
	case StopFiltered:
		return runevent.FailureContentFiltered, true
	}
	return "", false
}
