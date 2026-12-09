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
)

type rangeBaselineContext struct {
	instructions   string
	leadingContext string
}

// resolveRangeContext backtracks boundedly from start-1 (across forks via
// ReadHistory) to the nearest ContextEpoch, folds any subsequent ContextDelta
// via FoldContext, strips MemoryFragments, and redacts secrets.
func resolveRangeContext(ctx context.Context, br convapp.BranchRepo, o kernel.OwnerID, b kernel.BranchID, start, head kernel.Seq) (rangeBaselineContext, error) {
	if head < 1 || start <= 1 {
		return rangeBaselineContext{}, nil
	}
	anchor := min(start-1, head)
	cursor, err := convapp.NewReadHistory(br).From(ctx, o, b, wire.NodeRef{
		Branch: b,
		Seq:    anchor,
	})
	if err != nil {
		return rangeBaselineContext{}, err
	}
	var (
		revEntries []wire.PathEntry
		foundEpoch bool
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
	return rangeBaselineContext{
		instructions:   redact.Secrets(folded.Instructions),
		leadingContext: redact.Secrets(strings.Join(leading, "\n\n")),
	}, nil
}

func baselineContextItem(base rangeBaselineContext, seq kernel.Seq) map[string]any {
	if base.instructions == "" && base.leadingContext == "" {
		return nil
	}
	m := map[string]any{
		"type": "context_change",
		"seq":  int64(seq),
	}
	if base.instructions != "" {
		m["instructions"] = base.instructions
	}
	if base.leadingContext != "" {
		m["text"] = base.leadingContext
	}
	return m
}

func rangeContextChangeItems(e convdomain.PhysicalEntry, curInstr *string, hasCurInstr *bool) []map[string]any {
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
		changed = !*hasCurInstr || redactedInstr != *curInstr
		*curInstr = redactedInstr
		*hasCurInstr = true
		newInstr = redactedInstr
		txt = redact.Secrets(frozenRangeContextText(e.Entry))
	} else if d, ok := wire.ContextDeltaOf(e.Entry); ok {
		if d.SetInstructions != nil {
			changed = true
			newInstr = redact.Secrets(*d.SetInstructions)
			*curInstr = newInstr
			*hasCurInstr = true
		}
		txt = redact.Secrets(frozenRangeContextText(e.Entry))
	} else {
		return nil
	}
	if !changed && txt == "" {
		return nil
	}
	item := map[string]any{
		"type": "context_change",
		"seq":  int64(e.Ref.Seq),
	}
	if !e.At.IsZero() {
		item["at"] = e.At.UTC().Format(time.RFC3339)
	}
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
