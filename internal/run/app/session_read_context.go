package app

import (
	"context"
	"strings"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/redact"
	"github.com/mochyai/mochy/internal/msg/wire"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
)

const (
	contextBacktrackInitialPage = 32
	contextBacktrackMaxPage     = 256
	askQuestionLookbackEntries  = 64
)

type rangeBaselineContext struct {
	instructions   string
	leadingContext string
	hasEpoch       bool
	hoistedRef     wire.NodeRef
}

func resolveRangeContext(ctx context.Context, br convapp.BranchRepo, o kernel.OwnerID, b kernel.BranchID, start, end, head kernel.Seq) (rangeBaselineContext, error) {
	if head < 1 {
		return rangeBaselineContext{}, nil
	}
	anchor := min(max(start-1, 1), head)
	cursor, err := convapp.NewReadHistory(br).From(ctx, o, b, wire.NodeRef{
		Branch: b,
		Seq:    anchor,
	})
	if err != nil {
		return rangeBaselineContext{}, err
	}
	var (
		revEntries        []wire.PathEntry
		foundEpoch        bool
		hasPriorModelTurn bool
	)
	for size := contextBacktrackInitialPage; ; size = min(size*2, contextBacktrackMaxPage) {
		page, next, err := cursor.Read(ctx, size)
		if err != nil {
			return rangeBaselineContext{}, err
		}
		if len(page) == 0 {
			break
		}
		for i := len(page) - 1; i >= 0; i-- {
			e := page[i]
			if isSupersededRangeEntry(e.Entry) {
				continue
			}
			if _, ok := wire.ContextEpochOf(e.Entry); ok {
				revEntries = append(revEntries, e)
				foundEpoch = true
				break
			}
			if _, ok := wire.ContextDeltaOf(e.Entry); ok {
				revEntries = append(revEntries, e)
				continue
			}
			if isModelTurnRangeEntry(e.Entry) {
				hasPriorModelTurn = true
			}
		}
		if foundEpoch || next == nil {
			break
		}
	}

	chron := make([]wire.PathEntry, len(revEntries))
	for i := range revEntries {
		chron[i] = revEntries[len(revEntries)-1-i]
	}
	folded := loopdomain.FoldContext(chron)
	var leading []string
	if folded.HasEpoch {
		for _, e := range chron[folded.EpochIndex:] {
			if txt := frozenRangeContextText(e.Entry); txt != "" {
				leading = append(leading, txt)
			}
		}
	}
	out := rangeBaselineContext{
		instructions:   folded.Instructions,
		leadingContext: strings.Join(leading, "\n\n"),
		hasEpoch:       folded.HasEpoch,
	}

	// hoistTurn1Epoch semantics: when neither a baseline epoch nor any prior
	// assistant/tool turn preceded the window, hoist the first non-legacy_baseline
	// ContextEpoch appearing before the first model/tool turn and record its Ref
	// so the body does not duplicate it.
	if !out.hasEpoch && !hasPriorModelTurn && start <= end {
		if err := hoistTurn1RangeEpoch(ctx, br, o, b, start, end, &out); err != nil {
			return rangeBaselineContext{}, err
		}
	}
	out.instructions = redact.Secrets(out.instructions)
	out.leadingContext = redact.Secrets(out.leadingContext)
	return out, nil
}

func hoistTurn1RangeEpoch(ctx context.Context, br convapp.BranchRepo, o kernel.OwnerID, b kernel.BranchID, start, end kernel.Seq, out *rangeBaselineContext) error {
	for cur := start; cur <= end; {
		sl, err := br.ReadPhysicalRange(ctx, o, b, cur, min(cur+seqReadPageSize-1, end))
		if err != nil {
			return err
		}
		if len(sl.Entries) == 0 {
			return nil
		}
		for _, e := range sl.Entries {
			if isSupersededRangeEntry(e.Entry) {
				continue
			}
			if isModelTurnRangeEntry(e.Entry) {
				return nil
			}
			if ep, ok := wire.ContextEpochOf(e.Entry); ok {
				if ep.Reason == wire.EpochReasonLegacyBaseline {
					return nil
				}
				out.instructions = ep.Instructions
				out.leadingContext = frozenRangeContextText(e.Entry)
				out.hasEpoch = true
				out.hoistedRef = e.Ref
				return nil
			}
		}
		if sl.ToSeq >= end || sl.ToSeq >= sl.Head {
			return nil
		}
		cur = sl.ToSeq + 1
	}
	return nil
}

func replayRangeInstructions(ctx context.Context, br convapp.BranchRepo, o kernel.OwnerID, b kernel.BranchID, start, upTo kernel.Seq, hoistedRef wire.NodeRef, curInstr string) (string, error) {
	for cur := start; cur <= upTo; {
		sl, err := br.ReadPhysicalRange(ctx, o, b, cur, min(cur+seqReadPageSize-1, upTo))
		if err != nil {
			return "", err
		}
		if len(sl.Entries) == 0 {
			return curInstr, nil
		}
		for _, e := range sl.Entries {
			if isSupersededRangeEntry(e.Entry) || (hoistedRef != (wire.NodeRef{}) && e.Ref == hoistedRef) {
				continue
			}
			if ep, ok := wire.ContextEpochOf(e.Entry); ok {
				curInstr = redact.Secrets(ep.Instructions)
			} else if d, ok := wire.ContextDeltaOf(e.Entry); ok && d.SetInstructions != nil {
				curInstr = redact.Secrets(*d.SetInstructions)
			}
		}
		if sl.ToSeq >= upTo || sl.ToSeq >= sl.Head {
			return curInstr, nil
		}
		cur = sl.ToSeq + 1
	}
	return curInstr, nil
}

func rangeContextChangeItems(e convdomain.PhysicalEntry, curInstr *string) []map[string]any {
	if isSupersededRangeEntry(e.Entry) {
		return nil
	}
	var (
		changed  bool
		newInstr string
		txt      string
	)
	if ep, ok := wire.ContextEpochOf(e.Entry); ok {
		redactedInstr := redact.Secrets(ep.Instructions)
		changed = redactedInstr != *curInstr
		*curInstr = redactedInstr
		newInstr = redactedInstr
		txt = redact.Secrets(frozenRangeContextText(e.Entry))
	} else if d, ok := wire.ContextDeltaOf(e.Entry); ok {
		if d.SetInstructions != nil {
			changed = true
			newInstr = redact.Secrets(*d.SetInstructions)
			*curInstr = newInstr
		}
		txt = redact.Secrets(frozenRangeContextText(e.Entry))
	} else {
		return nil
	}
	if !changed && txt == "" {
		return nil
	}
	at := ""
	if !e.At.IsZero() {
		at = e.At.UTC().Format(time.RFC3339)
	}
	mkItem := func() map[string]any {
		m := map[string]any{
			"type": "context_change",
			"seq":  int64(e.Ref.Seq),
		}
		if at != "" {
			m["at"] = at
		}
		return m
	}
	// If both instructions and text are large (measuring marshaled JSON bytes
	// to account for HTML-escaped characters like <, >, &), emit them as
	// separate items so each item has at most one oversized field to paginate.
	if changed && txt != "" && jsonByteLen(newInstr)+jsonByteLen(txt) > maxSeqReadBytes/2 {
		m1 := mkItem()
		m1["instructions"] = newInstr
		m2 := mkItem()
		m2["text"] = txt
		return []map[string]any{m1, m2}
	}
	item := mkItem()
	if changed {
		item["instructions"] = newInstr
	}
	if txt != "" {
		item["text"] = txt
	}
	return []map[string]any{item}
}

// frozenRangeContextText extracts model-visible frozen context text while
// strictly excluding ContextEpoch.MemoryFragments to prevent self-loops.
func frozenRangeContextText(e wire.Entry) string {
	switch c := e.(type) {
	case wire.ContextEpochEntry:
		return strings.TrimSpace(c.Text)
	case wire.ContextDeltaEntry:
		return strings.TrimSpace(c.Text)
	case wire.Node:
		if c.Superseded || c.Role != wire.RoleInjection {
			return ""
		}
		if c.ContextEpoch == nil && c.ContextDelta == nil {
			return ""
		}
		var parts []string
		for _, p := range c.Parts {
			if t, ok := p.(wire.Text); ok && strings.TrimSpace(t.Text) != "" {
				parts = append(parts, t.Text)
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}

func isSupersededRangeEntry(e wire.Entry) bool {
	n, ok := e.(wire.Node)
	return ok && n.Superseded
}

func isModelTurnRangeEntry(e wire.Entry) bool {
	n, ok := e.(wire.Node)
	return ok && !n.Superseded && (n.Role == wire.RoleAssistant || n.Role == wire.RoleTool)
}

// askQuestionCache memoizes a single bounded backward lookup of prior
// AskUserQuestion tool_call arguments before the current page's starting seq.
type askQuestionCache struct {
	loaded bool
	args   map[string]string
}

func (c *askQuestionCache) lookup(ctx context.Context, br convapp.BranchRepo, o kernel.OwnerID, b kernel.BranchID, beforeSeq kernel.Seq, callID string) (string, bool, error) {
	if callID == "" || beforeSeq < 1 {
		return "", false, nil
	}
	if !c.loaded {
		c.loaded = true
		c.args = map[string]string{}
		cursor, err := convapp.NewReadHistory(br).From(ctx, o, b, wire.NodeRef{
			Branch: b,
			Seq:    beforeSeq,
		})
		if err != nil {
			return "", false, err
		}
		page, _, err := cursor.Read(ctx, askQuestionLookbackEntries)
		if err != nil {
			return "", false, err
		}
		for i := len(page) - 1; i >= 0; i-- {
			n, ok := page[i].Entry.(wire.Node)
			if !ok || n.Superseded {
				continue
			}
			for _, p := range n.Parts {
				if tc, ok := p.(wire.ToolCall); ok && tc.Name == "AskUserQuestion" && tc.CallID != "" {
					if _, exists := c.args[tc.CallID]; !exists {
						c.args[tc.CallID] = redact.Secrets(tc.Args)
					}
				}
			}
		}
	}
	v, ok := c.args[callID]
	return v, ok, nil
}
