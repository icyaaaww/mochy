package domain

import (
	"encoding/json"
	"iter"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// Extraction budgets: the newest MaxRolloutBytes of response items, each
// stored node at most MaxRecordBytes (a larger one is never read).
const (
	MaxRolloutBytes   = 8 << 20
	MaxRecordBytes    = 1 << 20
	omittedEvidence   = "[... response items omitted ...]\n"
	truncationReserve = 96
)

// Evidence is a model-independent response item and its provenance tier.
type Evidence struct {
	Item       map[string]any
	tier       int
	humanReply bool
}

const (
	humanTier = iota
	finalTier
	otherAgentTier
	commentaryTier
	contextTier
	toolTier
)

// askTool is the question tool; evidence names it request_user_input, as
// upstream's rollouts do.
const askTool = "AskUserQuestion"

func marked(text, start, end string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	return strings.HasPrefix(text, strings.ToLower(start)) && strings.HasSuffix(text, strings.ToLower(end))
}

// legacyProfilePrefix opens every hidden profile message the old
// system's retired memory injection wrote into history, which an import
// brings along as injections. It is a frozen data format: evidence never
// learns from those generated profiles, as the old pipeline never did.
const legacyProfilePrefix = "根据用户云空间记忆文件 .agents/memory/memory.md 自动注入\n"

func excludedMemoryFragment(text string) bool {
	return marked(text, "# AGENTS.md instructions", "</INSTRUCTIONS>") || marked(text, "<skill>", "</skill>")
}

// display is the part of a node's display evidence reads; whether it
// marks a notice is wire.IsNotice's.
type display struct {
	Ask struct {
		Status  string `json:"status"`
		Answers []struct {
			Selected []string `json:"selected"`
			Other    string   `json:"other"`
		} `json:"answers"`
	} `json:"ask_user_question"`
}

func displayOf(n wire.Node) display {
	var d display
	if len(n.Display) > 0 && json.Unmarshal(n.Display, &d) != nil {
		return display{}
	}
	return d
}

// MessageEvidence maps a stored node to response items, keeping call ids
// and dropping reasoning and provider internals. A task notification is
// another agent's word, never the user's. An epoch or delta is the
// environment, tool and skill directory the harness showed, not anything
// said in the conversation, so it is no evidence, in whatever form history
// stores it.
func MessageEvidence(n wire.Node) []Evidence {
	if n.Superseded || wire.IsContextEntry(n) {
		return nil
	}
	d := displayOf(n)
	var out []Evidence
	if n.Role == wire.RoleTool {
		for _, p := range n.Parts {
			r, ok := p.(wire.ToolResult)
			if !ok {
				continue
			}
			item := Evidence{Item: map[string]any{"type": "function_call_output", "call_id": r.CallID, "output": r.Content}, tier: toolTier}
			if d.Ask.Status == "answered" {
				for _, a := range d.Ask.Answers {
					if len(a.Selected) > 0 || strings.TrimSpace(a.Other) != "" {
						item.humanReply = true
					}
				}
			}
			out = append(out, item)
		}
		return out
	}
	if n.Role == wire.RoleInjection && strings.HasPrefix(textOf(n), legacyProfilePrefix) {
		return nil
	}
	tier := finalTier
	text := strings.TrimSpace(textOf(n))
	agentContent := wire.IsNotice(n.Display) || strings.HasPrefix(text, "<subagent_notification>") ||
		strings.HasPrefix(text, "Message Type:") && strings.Contains(text, "\nTask name:") && strings.Contains(text, "\nSender:") && strings.Contains(text, "\nPayload:")
	user := n.Role == wire.RoleUser || n.Role == wire.RoleInjection
	switch {
	case agentContent:
		tier = otherAgentTier
	case user:
		tier = humanTier
		if n.Role == wire.RoleInjection || marked(text, "<environment_context>", "</environment_context>") {
			tier = contextTier
		}
	}
	role, kind := "user", "input_text"
	if n.Role == wire.RoleAssistant {
		role, kind = "assistant", "output_text"
	}
	var content []map[string]string
	add := func(text string) {
		if text == "" || user && excludedMemoryFragment(text) {
			return
		}
		content = append(content, map[string]string{"type": kind, "text": text})
	}
	var calls []Evidence
	for _, p := range n.Parts {
		switch p := p.(type) {
		case wire.Text:
			add(p.Text)
		case wire.Image:
			add("[image omitted]")
		case wire.File:
			add("[media omitted]")
		case wire.ToolCall:
			name := p.Name
			if name == askTool {
				name = "request_user_input"
			}
			calls = append(calls, Evidence{Item: map[string]any{"type": "function_call", "name": name, "call_id": p.CallID, "arguments": p.Args}, tier: toolTier})
		}
	}
	if len(content) > 0 {
		item := map[string]any{"type": "message", "role": role, "content": content}
		if agentContent {
			item["author"] = ""
		}
		out = append(out, Evidence{Item: item, tier: tier})
	}
	return append(out, calls...)
}

func textOf(n wire.Node) string {
	var b strings.Builder
	for _, p := range n.Parts {
		if t, ok := p.(wire.Text); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// RecentEvidence keeps the newest response items that fit MaxRolloutBytes:
// it walks records newest first, stops at the first item that does not fit
// and restores source order (rollout_input.rs).
func RecentEvidence(records iter.Seq2[wire.Node, error]) ([]Evidence, error) {
	remaining := MaxRolloutBytes
	var selected []Evidence
	for record, err := range records {
		if err != nil {
			return nil, err
		}
		items := MessageEvidence(record)
		for i := len(items) - 1; i >= 0; i-- {
			encoded, _ := json.Marshal(items[i].Item) // strings and string maps only
			if len(encoded) > remaining {
				slices.Reverse(selected)
				return selected, nil
			}
			remaining -= len(encoded)
			selected = append(selected, items[i])
		}
	}
	slices.Reverse(selected)
	return selected, nil
}

const (
	// effectiveContextWindowPercent is ModelInfo.effective_context_window_percent's
	// serde default, which every bundled model keeps.
	effectiveContextWindowPercent = 95
	// rolloutContextWindowPercent and defaultRolloutTokenLimit are
	// stage_one's CONTEXT_WINDOW_PERCENT and DEFAULT_ROLLOUT_TOKEN_LIMIT.
	rolloutContextWindowPercent = 70
	defaultRolloutTokenLimit    = 150000
)

// RolloutTokenLimit is 70% of the model's effective window, the fallback
// when the window is unknown.
func RolloutTokenLimit(contextWindow int) int {
	if contextWindow <= 0 {
		return defaultRolloutTokenLimit
	}
	return max(contextWindow*effectiveContextWindowPercent/100*rolloutContextWindowPercent/100, 1)
}

// SerializeEvidence orders items by provenance tier, selects newest first
// within the budget, then restores chronological order with omission
// markers. A human reply to a question is shown with its question.
func SerializeEvidence(items []Evidence, tokenLimit int) string {
	type row struct {
		tier int
		text string
	}
	rows := make([]row, 0, len(items))
	questions := map[string]string{}
	for _, item := range items {
		tier := item.tier
		callID, _ := item.Item["call_id"].(string)
		kind, _ := item.Item["type"].(string)
		if kind == "function_call" && item.Item["name"] == "request_user_input" {
			questions[callID], _ = item.Item["arguments"].(string)
		}
		encoded, _ := json.Marshal(item.Item) // strings and string maps only
		text := string(encoded)
		if question, ok := questions[callID]; ok && kind == "function_call_output" {
			if item.humanReply {
				tier = humanTier
			}
			output, _ := item.Item["output"].(string)
			var response struct {
				Answers map[string]struct {
					Answers []string `json:"answers"`
				} `json:"answers"`
			}
			if json.Unmarshal([]byte(output), &response) == nil {
				for _, answer := range response.Answers {
					for _, value := range answer.Answers {
						if strings.TrimSpace(value) != "" {
							tier = humanTier
						}
					}
				}
			}
			if tier == humanTier {
				text = "Assistant question: " + question + "\nHuman reply: " + text
				delete(questions, callID)
			}
		}
		text = RedactSecrets(text)
		if tier == toolTier && kind == "function_call_output" {
			text = TruncateBytes(text, 8000-truncationReserve)
		}
		text = TruncateBytes(text, 10000-truncationReserve)
		label := []string{"human user", "assistant final", "other agent", "assistant commentary", "harness context", "tool"}[tier]
		rows = append(rows, row{tier, "[" + label + "]\n" + text + "\n"})
	}
	remaining := max(tokenLimit*4-len(omittedEvidence), 0)
	selected := make([]string, len(rows))
	for tier := humanTier; tier <= toolTier; tier++ {
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].tier != tier || remaining <= len(omittedEvidence)+truncationReserve {
				continue
			}
			budget := remaining - len(omittedEvidence)
			text := rows[i].text
			if len(text) > budget {
				text = TruncateBytes(text, budget-truncationReserve)
			}
			remaining = max(remaining-len(text)-len(omittedEvidence), 0)
			selected[i] = text
		}
	}
	var rendered strings.Builder
	gap := false
	for _, text := range selected {
		if text != "" {
			rendered.WriteString(text)
			gap = false
		} else if !gap {
			rendered.WriteString(omittedEvidence)
			gap = true
		}
	}
	if rendered.Len() > max(tokenLimit, 0)*4 {
		return ""
	}
	return rendered.String()
}
