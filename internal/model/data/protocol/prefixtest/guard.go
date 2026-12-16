// Package prefixtest implements the Layer-2 wire-level prompt prefix guard
// over raw HTTP request JSON emitted to model endpoints. It groups requests by
// (Format, Origin, InlineImages), strips ephemeral moving cache_control
// breakpoints, and verifies byte-for-byte prefix stability across turns.
package prefixtest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mochyai/mochy/internal/model/domain"
)

// Key groups wire requests expected to share a stable prefix. Changing Format,
// Origin (channel/model failover where originModel strips foreign Extras), or
// InlineImages (fallback from image URLs to inline base64) starts a distinct
// baseline.
type Key struct {
	Format       domain.Format
	Origin       string
	InlineImages bool
}

// Allow declares explicit, intentional prefix mutations permitted on a request.
type Allow struct {
	// NewEpoch permits a complete prefix reset (compaction, compat_version, or re-bake).
	NewEpoch bool
	// ToolsAdded permits appending new tools to the tail of tools[] while
	// requiring existing tools[0..prevLen-1], system, and messages[0..prevLen-1]
	// to remain byte-identical.
	ToolsAdded bool
	// InstructionsChanged permits replacing system instructions while requiring
	// tools[] (or its prior prefix when ToolsAdded is also true) and
	// messages[0..prevLen-1] to remain byte-identical.
	InstructionsChanged bool
}

// Snapshot is the normalized, canonicalized prefix view of one HTTP request body.
type Snapshot struct {
	Tools               []string // canonical JSON per tool declaration
	ToolsHash           string
	System              string // canonical JSON of system / systemInstruction / leading system messages
	SystemHash          string
	Messages            []string // canonical JSON per conversation turn message
	MessagePrefixHashes []string // rolling sha256 over Tools+System? No: rolling over Messages[0..i]
}

// Guard tracks the last recorded Snapshot per Key and checks consecutive wire
// requests within the same Key for unintended prefix drift.
type Guard struct {
	prev map[Key]Snapshot
}

// NewGuard returns an empty Layer-2 wire prefix guard.
func NewGuard() *Guard {
	return &Guard{prev: map[Key]Snapshot{}}
}

// Record parses and normalizes rawBody for key and verifies it against the
// previous request under the same key (if any). On success it advances key's
// baseline to the new snapshot.
func (g *Guard) Record(key Key, rawBody []byte, allow Allow) (Snapshot, error) {
	curr, err := Extract(key.Format, rawBody)
	if err != nil {
		return Snapshot{}, err
	}
	prev, hasPrev := g.prev[key]
	if !hasPrev || allow.NewEpoch {
		g.prev[key] = curr
		return curr, nil
	}
	if err := compare(key, prev, curr, allow); err != nil {
		return curr, err
	}
	g.prev[key] = curr
	return curr, nil
}

func compare(key Key, prev, curr Snapshot, allow Allow) error {
	// 1. Tools section: strict equality unless ToolsAdded (which enforces grow-only tail append).
	if allow.ToolsAdded {
		if len(curr.Tools) < len(prev.Tools) {
			return fmt.Errorf("wire prefix drift (%+v): tools shrank from %d to %d despite ToolsAdded",
				key, len(prev.Tools), len(curr.Tools))
		}
		for i := range prev.Tools {
			if curr.Tools[i] != prev.Tools[i] {
				return fmt.Errorf("wire prefix drift (%+v): tools[%d] mutated during tail append:\nprev: %s\ncurr: %s",
					key, i, prev.Tools[i], curr.Tools[i])
			}
		}
	} else if curr.ToolsHash != prev.ToolsHash {
		return fmt.Errorf("wire prefix drift (%+v): tools changed (prev=%d curr=%d):\nprev: %s\ncurr: %s",
			key, len(prev.Tools), len(curr.Tools), strings.Join(prev.Tools, ","), strings.Join(curr.Tools, ","))
	}

	// 2. System section: strict equality unless InstructionsChanged.
	if !allow.InstructionsChanged && curr.SystemHash != prev.SystemHash {
		return fmt.Errorf("wire prefix drift (%+v): system changed:\nprev: %s\ncurr: %s",
			key, prev.System, curr.System)
	}

	// 3. Messages prefix: must never shrink and every previous message must remain byte-identical.
	if len(curr.Messages) < len(prev.Messages) {
		return fmt.Errorf("wire prefix drift (%+v): messages shrank from %d to %d",
			key, len(prev.Messages), len(curr.Messages))
	}
	if len(prev.Messages) > 0 && curr.MessagePrefixHashes[len(prev.Messages)-1] != prev.MessagePrefixHashes[len(prev.Messages)-1] {
		for i := range prev.Messages {
			if curr.Messages[i] != prev.Messages[i] {
				return fmt.Errorf("wire prefix drift (%+v): messages[%d] mutated:\nprev: %s\ncurr: %s",
					key, i, prev.Messages[i], curr.Messages[i])
			}
		}
		return fmt.Errorf("wire prefix drift (%+v): message prefix hash mismatch at index %d", key, len(prev.Messages)-1)
	}
	return nil
}

// Extract decodes rawBody according to format, strips ephemeral moving cache
// control markers, and returns its canonical Snapshot.
func Extract(f domain.Format, rawBody []byte) (Snapshot, error) {
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		return Snapshot{}, fmt.Errorf("prefixtest: decode %s body: %w", f, err)
	}

	var (
		rawTools []any
		rawSys   any
		rawMsgs  []any
	)
	switch f {
	case domain.FormatAnthropic:
		clean := stripKey(body, "cache_control").(map[string]any)
		rawTools, _ = clean["tools"].([]any)
		rawSys = clean["system"]
		rawMsgs, _ = clean["messages"].([]any)
	case domain.FormatGoogle:
		rawTools = extractGeminiTools(body["tools"])
		rawSys = body["systemInstruction"]
		rawMsgs, _ = body["contents"].([]any)
	case domain.FormatOpenAIResponses:
		rawTools, _ = body["tools"].([]any)
		allMsgs, _ := body["input"].([]any)
		rawSys, rawMsgs = splitChatSystem(allMsgs)
	case domain.FormatOpenAI, domain.FormatDeepSeek, domain.FormatOllama, domain.FormatNewAPI, domain.FormatOpenRouter:
		rawTools, _ = body["tools"].([]any)
		allMsgs, _ := body["messages"].([]any)
		rawSys, rawMsgs = splitChatSystem(allMsgs)
	default:
		return Snapshot{}, fmt.Errorf("prefixtest: unsupported format %q", f)
	}

	return buildSnapshot(rawTools, rawSys, rawMsgs)
}

func buildSnapshot(rawTools []any, rawSys any, rawMsgs []any) (Snapshot, error) {
	var snap Snapshot
	snap.Tools = make([]string, len(rawTools))
	for i, t := range rawTools {
		c, err := canonicalJSON(t)
		if err != nil {
			return Snapshot{}, err
		}
		snap.Tools[i] = c
	}
	toolsBytes, err := canonicalJSON(rawTools)
	if err != nil {
		return Snapshot{}, err
	}
	snap.ToolsHash = sha256Hex(toolsBytes)

	sysCanon, err := canonicalJSON(rawSys)
	if err != nil {
		return Snapshot{}, err
	}
	snap.System = sysCanon
	snap.SystemHash = sha256Hex(sysCanon)

	snap.Messages = make([]string, len(rawMsgs))
	snap.MessagePrefixHashes = make([]string, len(rawMsgs))
	prevHash := sha256Hex("messages:v1")
	for i, m := range rawMsgs {
		c, err := canonicalJSON(m)
		if err != nil {
			return Snapshot{}, err
		}
		snap.Messages[i] = c
		prevHash = sha256Hex(prevHash + "\x00" + c)
		snap.MessagePrefixHashes[i] = prevHash
	}
	return snap, nil
}

// extractGeminiTools unpacks Gemini's tools=[{functionDeclarations:[...]}]
// wrapper into one entry per function declaration (preserving any non-function
// tool objects verbatim) so grow-only tail tool appends compare per tool.
func extractGeminiTools(v any) []any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []any
	for _, entry := range arr {
		m, ok := entry.(map[string]any)
		if !ok {
			out = append(out, entry)
			continue
		}
		if decls, ok := m["functionDeclarations"].([]any); ok && len(m) == 1 {
			out = append(out, decls...)
			continue
		}
		out = append(out, entry)
	}
	return out
}

// splitChatSystem separates leading system/developer messages from the
// conversation turn messages in Chat Completions, OpenRouter, and Responses
// wire bodies.
func splitChatSystem(msgs []any) (sys []any, rest []any) {
	cut := 0
	for cut < len(msgs) {
		m, ok := msgs[cut].(map[string]any)
		if !ok {
			break
		}
		role, _ := m["role"].(string)
		if role != "system" && role != "developer" {
			break
		}
		cut++
	}
	if cut > 0 {
		sys = msgs[:cut]
	}
	rest = msgs[cut:]
	return sys, rest
}

// stripKey recursively clones v with every object property named drop removed.
func stripKey(v any, drop string) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == drop {
				continue
			}
			out[k] = stripKey(val, drop)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = stripKey(elem, drop)
		}
		return out
	default:
		return v
	}
}

func canonicalJSON(v any) (string, error) {
	if v == nil {
		return "null", nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
