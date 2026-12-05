package loop

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Skill progressive-loading token budgets, using toolsdomain.BytesPerToken
// (4 UTF-8 bytes per estimated token).
const (
	MaxSkillDescTokens         = 400
	RecoveredSkillMaxTokens    = 5000
	RecoveredSkillsTotalTokens = 25000
)

// CompactedSkill is a live-loaded candidate skill considered for
// post-compaction recovery into a newly opened ContextEpoch.
type CompactedSkill struct {
	Name     string
	BasePath string
	Content  string
}

// PlannedRecoveredSkill is the in-memory rendering and metadata payload for
// one skill recovered into a compaction ContextEpoch. Only Name, ContentHash
// (empty when Truncated), and Truncated are persisted on wire.ContextEpoch;
// BasePath and Content are frozen once in Node.Parts.
type PlannedRecoveredSkill struct {
	Name        string
	BasePath    string
	Content     string
	ContentHash string
	Truncated   bool
}

// truncateTokensHead caps s to at most maxTokens * 4 UTF-8 bytes on a rune
// boundary, appending "…" when truncated so the result stays strictly within
// the byte budget without splitting any UTF-8 rune.
func truncateTokensHead(s string, maxTokens int) string {
	budget := max(maxTokens, 0) * toolsdomain.BytesPerToken
	if len(s) <= budget {
		return s
	}
	const ellipsis = "…"
	if budget < len(ellipsis) {
		return ""
	}
	cut := floorRuneBoundary(s, budget-len(ellipsis))
	return s[:cut] + ellipsis
}

func floorRuneBoundary(s string, limit int) int {
	if limit >= len(s) {
		return len(s)
	}
	if limit <= 0 {
		return 0
	}
	n := limit
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

// ParseSkillCallName extracts the "name" field from activate_skill JSON args.
func ParseSkillCallName(args string) string {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return ""
	}
	return in.Name
}

func skillContentHeader(name string) string {
	return fmt.Sprintf("<skill_content name=%q>\n", name)
}

func truncatedReinvokePrefix(name string) string {
	return fmt.Sprintf("(Re-invocation of %q — the previously loaded copy was truncated by compaction; the full instructions follow.)\n\n", name)
}

func recoveredTruncationMarker(name string) string {
	return fmt.Sprintf("\n\n[... skill content truncated for compaction; call activate_skill with name %q if you need the full instructions]\n</skill_content>", name)
}

type skillToolMatch int

const (
	skillToolUnrelated skillToolMatch = iota
	skillToolExact
	skillToolDifferent
)

// matchSkillToolNode inspects a RoleTool node's activate_skill results from
// newest to oldest, stripping truncatedReinvokePrefix(name) before comparing
// against expected. It distinguishes an exact copy, a different (stale) full
// copy of the same skill, and unrelated results (including elided stubs).
func matchSkillToolNode(n wire.Node, header, reinvoke, expected string) skillToolMatch {
	if n.Superseded || n.Role != wire.RoleTool {
		return skillToolUnrelated
	}
	for j := len(n.Parts) - 1; j >= 0; j-- {
		tr, ok := n.Parts[j].(wire.ToolResult)
		if !ok || tr.Name != toolsdomain.ToolActivateSkill || tr.Status != wire.ToolOK {
			continue
		}
		body := strings.TrimPrefix(tr.Content, reinvoke)
		if body == expected {
			return skillToolExact
		}
		if strings.HasPrefix(body, header) {
			return skillToolDifferent
		}
	}
	return skillToolUnrelated
}

// ElideDuplicateSkill checks visible post-segment history for an already-loaded
// copy of skill name matching rendered:
//   - Non-<skill_content> results (such as shaped/unsaved >30KB previews) are
//     returned unchanged so partial previews are never mis-elided or labelled
//     as full instructions.
//   - Byte-identical prior activate_skill ToolResult -> short unchanged notice.
//   - Hash-identical untruncated RecoveredSkills entry of the current epoch
//     (the only one a request shows, as its snapshot) -> short
//     re-invocation override instructing the model to follow those instructions
//     now (including setup steps), provided the epoch is not the only copy
//     (a segment-bound compaction epoch is hidden on forks that drop its
//     segment, so if no earlier uncompacted tool result carries the same body,
//     full rendered content is kept).
//   - Truncated RecoveredSkills entry of the current epoch (with no newer
//     full copy) -> full rendered content prefixed with a re-invocation
//     notice.
//   - Otherwise (not visible post-segment, recovered only by an earlier
//     epoch or one the request does not show, or without a fork-safe copy,
//     omitted by compaction budget, or SKILL.md edited so content differs)
//     -> rendered unchanged.
//
// The current epoch is the one FoldContext folds: the last one not
// superseded.
func ElideDuplicateSkill(entries []wire.PathEntry, seg *convdomain.SegmentView, name, rendered string) string {
	if name == "" || rendered == "" {
		return rendered
	}
	header := skillContentHeader(name)
	if !strings.HasPrefix(rendered, header) {
		return rendered
	}
	start, inEffect := 0, ""
	if activeSeg, segIdx := activeSegmentOf(entries, seg); activeSeg != nil && segIdx >= 0 {
		start, inEffect = segIdx+1, activeSeg.ID
	}
	reinvoke := truncatedReinvokePrefix(name)
	var renderedHash string
	current := true
	for i := len(entries) - 1; i >= start; i-- {
		e := entries[i].Entry
		if superseded(e) {
			continue
		}
		if n, ok := e.(wire.Node); ok {
			switch matchSkillToolNode(n, header, reinvoke, rendered) {
			case skillToolExact:
				return fmt.Sprintf("Skill %q is already loaded above; instructions unchanged.", name)
			case skillToolDifferent:
				return rendered
			}
		}
		ep, ok := wire.ContextEpochOf(e)
		if !ok || !current {
			continue
		}
		current = false
		if !epochShown(ep.SegmentID, inEffect) {
			continue
		}
		for _, rs := range ep.RecoveredSkills {
			if rs.Name != name {
				continue
			}
			if rs.Truncated {
				return reinvoke + rendered
			}
			if renderedHash == "" {
				renderedHash = wire.SkillContentHash(rendered)
			}
			if rs.ContentHash != "" && rs.ContentHash == renderedHash &&
				(ep.SegmentID == "" || hasExactSkillInTail(entries[:i], name, rendered)) {
				return fmt.Sprintf("Skill %q was loaded earlier (see the recovered-skills reminder above); this is a NEW invocation — follow those instructions now, including any setup steps.", name)
			}
			return rendered
		}
	}
	return rendered
}

// CollectCompactedSkillNames returns the distinct skill names invoked before or
// at seg.UpTo, ordered by their most recent successful invocation anywhere on
// the branch path (including elided re-invocations in the kept tail so a
// recently re-used skill keeps top recovery priority when the budget is tight).
// Because branch paths are append-only from seq 1 across compactions, scanning
// real non-superseded activate_skill calls preserves true invocation recency
// across multiple compactions without inverting kept-tail order against prior
// ContextEpoch entries.
func CollectCompactedSkillNames(entries []wire.PathEntry, seg *convdomain.SegmentView) []string {
	activeSeg, segIdx := activeSegmentOf(entries, seg)
	if activeSeg == nil || segIdx < 0 {
		return nil
	}
	var activeCalls map[string]string
	var invoked []string
	compacted := make(map[string]bool)
	for i, e := range entries {
		n, ok := e.Entry.(wire.Node)
		if !ok || n.Superseded {
			continue
		}
		switch n.Role {
		case wire.RoleAssistant:
			if n.Incomplete {
				continue
			}
			activeCalls = nil
			for _, p := range n.Parts {
				tc, ok := p.(wire.ToolCall)
				if !ok || tc.Name != toolsdomain.ToolActivateSkill {
					continue
				}
				if name := ParseSkillCallName(tc.Args); name != "" {
					if activeCalls == nil {
						activeCalls = make(map[string]string)
					}
					activeCalls[tc.CallID] = name
				}
			}
		case wire.RoleTool:
			for _, p := range n.Parts {
				tr, ok := p.(wire.ToolResult)
				if !ok || tr.Name != toolsdomain.ToolActivateSkill || tr.Status != wire.ToolOK {
					continue
				}
				if name := activeCalls[tr.CallID]; name != "" {
					invoked = append(invoked, name)
					if i <= segIdx {
						compacted[name] = true
					}
				}
			}
		}
	}
	if len(compacted) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(compacted))
	out := make([]string, 0, len(compacted))
	for i := len(invoked) - 1; i >= 0; i-- {
		name := invoked[i]
		if !compacted[name] || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// PlanRecoveredSkills filters candidates already visible verbatim in keptTail,
// applies the per-skill 5K-token rune-safe truncation cap, and greedily packs
// candidates into the 25K-token total recovery budget (continuing past oversize
// candidates so smaller earlier skills can still fit).
func PlanRecoveredSkills(keptTail []wire.PathEntry, candidates []CompactedSkill) (planned []PlannedRecoveredSkill, omitted []string) {
	if len(candidates) == 0 {
		return nil, nil
	}
	const maxSkillBytes = RecoveredSkillMaxTokens * toolsdomain.BytesPerToken
	seen := make(map[string]bool, len(candidates))
	usedTokens := 0
	for _, cand := range candidates {
		if cand.Name == "" || cand.Content == "" || seen[cand.Name] {
			continue
		}
		seen[cand.Name] = true
		if hasExactSkillInTail(keptTail, cand.Name, cand.Content) {
			continue
		}
		content := cand.Content
		truncated := false
		contentHash := ""
		if len(content) > maxSkillBytes {
			marker := recoveredTruncationMarker(cand.Name)
			content = content[:floorRuneBoundary(content, maxSkillBytes-len(marker))] + marker
			truncated = true
		} else {
			contentHash = wire.SkillContentHash(content)
		}
		toks := (len(content) + toolsdomain.BytesPerToken - 1) / toolsdomain.BytesPerToken
		if usedTokens+toks > RecoveredSkillsTotalTokens {
			omitted = append(omitted, cand.Name)
			continue
		}
		usedTokens += toks
		planned = append(planned, PlannedRecoveredSkill{
			Name:        cand.Name,
			BasePath:    cand.BasePath,
			Content:     content,
			ContentHash: contentHash,
			Truncated:   truncated,
		})
	}
	return planned, omitted
}

func hasExactSkillInTail(tail []wire.PathEntry, name, content string) bool {
	header := skillContentHeader(name)
	reinvoke := truncatedReinvokePrefix(name)
	for i := len(tail) - 1; i >= 0; i-- {
		n, ok := tail[i].Entry.(wire.Node)
		if !ok {
			continue
		}
		switch matchSkillToolNode(n, header, reinvoke, content) {
		case skillToolExact:
			return true
		case skillToolDifferent:
			return false
		}
	}
	return false
}
