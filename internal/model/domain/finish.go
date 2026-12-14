package domain

import "strings"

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

// ClassifyFinish classifies a finish reason, ignoring case and surrounding
// space. Only known cut-short reasons are incomplete: providers disagree on
// spelling (Gemini ends tool calls with STOP), so empty and unknown values
// are complete. Protocol rows translate their own reasons first.
func ClassifyFinish(reason string) FinishClass {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "length", "max_tokens":
		return FinishTruncated
	case "model_context_window_exceeded":
		return FinishWindow
	case "content_filter", "safety", "recitation", "refusal", "blocklist", "prohibited_content", "spii":
		return FinishStoppedEarly
	}
	return FinishComplete
}

// CutAtLength reports an output cut at a length: its token limit or the
// context window.
func (c FinishClass) CutAtLength() bool {
	return c == FinishTruncated || c == FinishWindow
}
