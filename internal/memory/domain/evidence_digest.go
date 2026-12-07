package domain

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// EstimateEvidenceDigestTokens estimates the token size of items when rendered
// in folded digest mode (tool payloads and notices folded into catalog lines).
func EstimateEvidenceDigestTokens(items []Evidence, priorQuestions map[string]string) int {
	total := 0
	for _, r := range renderEvidenceRows(items, priorQuestions, true) {
		total += EstimateTokens(r.text)
	}
	return total
}

// SerializeEvidenceDigest renders items in folded digest mode within
// tokenLimit, folding tool calls/outputs and consecutive external/other-agent
// notices into compact catalog lines pointing at ReadSession while keeping
// human messages, assistant replies, and source-context transitions intact.
func SerializeEvidenceDigest(items []Evidence, tokenLimit int, priorQuestions map[string]string) string {
	return selectEvidenceRows(renderEvidenceRows(items, priorQuestions, true), tokenLimit)
}

func renderEvidenceRows(items []Evidence, priorQuestions map[string]string, fold bool) []evidenceRow {
	labels := [...]string{
		"source system prompt updated",
		"human user",
		"assistant final",
		"other agent",
		"assistant commentary",
		"harness context",
		"tool",
	}

	rows := make([]evidenceRow, 0, len(items))
	questions := maps.Clone(priorQuestions)
	if questions == nil {
		questions = map[string]string{}
	}

	type noticeRun struct {
		count      int
		firstSeq   kernel.Seq
		lastSeq    kernel.Seq
		firstAt    time.Time
		totalChars int
	}
	var pendingNotice noticeRun
	flushNotices := func() {
		if pendingNotice.count == 0 {
			return
		}
		line := formatFoldedNotices(pendingNotice.count, pendingNotice.firstSeq, pendingNotice.lastSeq, pendingNotice.firstAt, pendingNotice.totalChars)
		rows = append(rows, evidenceRow{tier: otherAgentTier, prefix: "[other agent]\n", text: line})
		pendingNotice = noticeRun{}
	}

	for _, item := range items {
		tier := item.tier
		lbl := item.label
		if lbl == "" {
			lbl = labels[tier]
		}
		if item.rawText != "" {
			flushNotices()
			prefix := evidencePrefix(lbl, item.Seq, item.At)
			text := RedactSecrets(item.rawText)
			if !item.skipRowLimit {
				text = TruncateBytes(text, maxEvidenceRowBytes)
			}
			rows = append(rows, evidenceRow{tier: tier, prefix: prefix, text: prefix + text + "\n"})
			continue
		}

		callID, _ := item.Item["call_id"].(string)
		kind, _ := item.Item["type"].(string)
		if kind == "function_call" && item.Item["name"] == "request_user_input" {
			questions[callID], _ = item.Item["arguments"].(string)
		}
		question, hasQuestion := questions[callID]
		if hasQuestion && kind == "function_call_output" {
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
		}

		if fold && tier == otherAgentTier {
			sz := utf8.RuneCountInString(RedactSecrets(marshalNoEscapeHTML(item.Item)))
			if pendingNotice.count == 0 {
				pendingNotice = noticeRun{
					count: 1, firstSeq: item.Seq, lastSeq: item.Seq,
					firstAt: item.At, totalChars: sz,
				}
			} else {
				pendingNotice.count++
				if item.Seq > pendingNotice.lastSeq {
					pendingNotice.lastSeq = item.Seq
				}
				if pendingNotice.firstAt.IsZero() && !item.At.IsZero() {
					pendingNotice.firstAt = item.At
				}
				pendingNotice.totalChars += sz
			}
			continue
		}
		flushNotices()

		if item.label == "" {
			lbl = labels[tier]
		}
		prefix := evidencePrefix(lbl, item.Seq, item.At)

		isHumanAnswer := hasQuestion && kind == "function_call_output" && tier == humanTier
		if fold && tier == toolTier && !isHumanAnswer {
			rows = append(rows, evidenceRow{tier: tier, prefix: prefix, text: formatFoldedTool(item, kind)})
			continue
		}

		if kind == "function_call_output" && !isHumanAnswer {
			rawOut, _ := item.Item["output"].(string)
			redacted := RedactSecrets(rawOut)
			encoded, ok := encodeToolOutput(item.Item, redacted, maxEvidenceRowBytes)
			if !ok {
				continue
			}
			rows = append(rows, evidenceRow{
				tier:     tier,
				prefix:   prefix,
				text:     prefix + encoded + "\n",
				toolItem: item.Item,
				redacted: redacted,
			})
			continue
		}

		var text string
		if kind == "function_call_output" {
			m := maps.Clone(item.Item)
			rawOut, _ := m["output"].(string)
			m["output"] = RedactSecrets(rawOut)
			text = marshalNoEscapeHTML(m)
		} else {
			text = marshalNoEscapeHTML(item.Item)
		}
		if isHumanAnswer {
			text = "Assistant question: " + question + "\nHuman reply: " + text
			delete(questions, callID)
		}
		text = TruncateBytes(RedactSecrets(text), maxEvidenceRowBytes)
		rows = append(rows, evidenceRow{tier: tier, prefix: prefix, text: prefix + text + "\n"})
	}
	flushNotices()
	return rows
}

func formatFoldedTool(item Evidence, kind string) string {
	name, _ := item.Item["name"].(string)
	if name == "" {
		name = "unknown"
	}
	var meta []string
	if item.Seq > 0 {
		meta = append(meta, fmt.Sprintf("seq=%d", item.Seq))
	}
	if !item.At.IsZero() {
		meta = append(meta, "at="+item.At.UTC().Format(time.RFC3339))
	}
	if srcs, ok := item.Item["sources"].([]wire.SourceID); ok && len(srcs) > 0 {
		parts := make([]string, len(srcs))
		for i, s := range srcs {
			parts[i] = string(s)
		}
		meta = append(meta, "sources="+strings.Join(parts, ","))
	}
	metaStr := ""
	if len(meta) > 0 {
		metaStr = " (" + strings.Join(meta, ", ") + ")"
	}
	if kind == "function_call" {
		args, _ := item.Item["arguments"].(string)
		return fmt.Sprintf("[tool]%s call %s (args %d chars — use ReadSession to inspect)\n",
			metaStr, name, utf8.RuneCountInString(RedactSecrets(args)))
	}
	out, _ := item.Item["output"].(string)
	return fmt.Sprintf("[tool]%s result %s (output %d chars — use ReadSession to inspect)\n",
		metaStr, name, utf8.RuneCountInString(RedactSecrets(out)))
}

func formatFoldedNotices(count int, firstSeq, lastSeq kernel.Seq, firstAt time.Time, totalChars int) string {
	var meta []string
	switch {
	case firstSeq > 0 && lastSeq > firstSeq:
		meta = append(meta, fmt.Sprintf("seq=%d..%d", firstSeq, lastSeq))
	case firstSeq > 0:
		meta = append(meta, fmt.Sprintf("seq=%d", firstSeq))
	}
	if !firstAt.IsZero() {
		meta = append(meta, "at="+firstAt.UTC().Format(time.RFC3339))
	}
	metaStr := ""
	if len(meta) > 0 {
		metaStr = " (" + strings.Join(meta, ", ") + ")"
	}
	noun := "notice"
	if count > 1 {
		noun = "notices"
	}
	return fmt.Sprintf("[other agent]%s %d %s folded (output %d chars — use ReadSession to inspect)\n",
		metaStr, count, noun, totalChars)
}

// selectEvidenceRows picks rows by provenance tier (newest first within each
// tier) and restores chronological order with omission markers, budgeting
// strictly in EstimateTokens so both ASCII and CJK payloads respect tokenLimit.
func selectEvidenceRows(rows []evidenceRow, tokenLimit int) string {
	if tokenLimit <= 0 || len(rows) == 0 {
		return ""
	}
	omittedTok := EstimateTokens(omittedEvidence)
	reserveTok := 16
	remaining := max(tokenLimit-omittedTok, 0)
	selected := make([]string, len(rows))
	for tier := systemChangeTier; tier <= toolTier; tier++ {
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].tier != tier || remaining <= omittedTok+reserveTok {
				continue
			}
			budget := remaining - omittedTok
			text := rows[i].text
			if EstimateTokens(text) > budget {
				if rows[i].toolItem != nil {
					remTok := budget - EstimateTokens(rows[i].prefix) - 1
					if remTok <= reserveTok {
						continue
					}
					clipped := TruncateTokens(rows[i].redacted, remTok-reserveTok)
					enc, ok := encodeToolOutput(rows[i].toolItem, clipped, max(len(clipped)+512, 256))
					if !ok {
						continue
					}
					cand := rows[i].prefix + enc + "\n"
					if EstimateTokens(cand) > budget {
						excess := EstimateTokens(cand) - budget
						clipped = TruncateTokens(clipped, max(EstimateTokens(clipped)-excess-reserveTok, 1))
						enc, ok = encodeToolOutput(rows[i].toolItem, clipped, max(len(clipped)+512, 256))
						if !ok {
							continue
						}
						cand = rows[i].prefix + enc + "\n"
						if EstimateTokens(cand) > budget {
							continue
						}
					}
					text = cand
				} else {
					text = TruncateTokens(text, budget)
					if text != "" && !strings.HasSuffix(text, "\n") {
						text += "\n"
					}
				}
			}
			used := EstimateTokens(text)
			if used == 0 || used > budget {
				continue
			}
			remaining = max(remaining-used-omittedTok, 0)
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
	out := rendered.String()
	if EstimateTokens(out) > tokenLimit {
		return TruncateTokens(out, tokenLimit)
	}
	return out
}
