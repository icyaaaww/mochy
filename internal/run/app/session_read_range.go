package app

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

const (
	maxSeqReadEntries = 256
	// maxSeqReadBytes keeps final serialized JSON strictly under
	// toolsdomain.ResultLimit (30,000 B) so nextCursor / nextFromSeq are never
	// spilled or truncated to a 2 KB preview when a caller has no World.
	maxSeqReadBytes = toolsdomain.ResultLimit - 2000
	seqReadPageSize = 64
)

var truncatableItemFields = []string{"text", "output", "arguments", "instructions", "description"}

func truncateRunesEllipsis(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(r[:max(maxRunes, 0)])
	}
	return string(r[:maxRunes-3]) + "..."
}

func capSessionSummary(s SessionSummary) SessionSummary {
	s.Title = truncateRunesEllipsis(s.Title, 512)
	s.Preview = truncateRunesEllipsis(s.Preview, 512)
	return s
}

func (s SessionReads) readSeqRange(ctx context.Context, o kernel.OwnerID, a ReadSessionOptions, resumed *seqRangeCursor, maxChars int) (map[string]any, error) {
	var result map[string]any
	err := s.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
		result = nil
		entry, work, br, v, err := s.openSession(ctx, sn, o, a.Session, true, true)
		if err != nil {
			return err
		}

		var (
			frozenHead     kernel.Seq
			start          kernel.Seq
			end            kernel.Seq
			includeOutputs bool
			includeContext bool
			curSeq         kernel.Seq
		)
		if resumed != nil {
			if resumed.FrozenHead > v.Head {
				return convapp.ErrBadCursor
			}
			frozenHead = resumed.FrozenHead
			start = resumed.FromSeq
			end = resumed.ToSeq
			includeOutputs = resumed.IncludeOutputs
			includeContext = resumed.IncludeContext
			curSeq = resumed.Seq
		} else {
			frozenHead = v.Head
			start = max(kernel.Seq(*a.FromSeq), 2)
			end = frozenHead
			if a.ToSeq != nil && *a.ToSeq > 0 && kernel.Seq(*a.ToSeq) < end {
				end = kernel.Seq(*a.ToSeq)
			}
			includeOutputs = a.IncludeOutputs
			includeContext = a.IncludeContext
			curSeq = start
		}

		sessSummary := capSessionSummary(summary(*entry, work))
		placeholderNext := int64(end + 1)
		placeholderCur, err := kernel.EncodePageCursor(sessionCursor{
			Owner:   o,
			Session: a.Session,
			Range: &seqRangeCursor{
				FrozenHead:     frozenHead,
				FromSeq:        start,
				ToSeq:          end,
				MaxChars:       maxChars,
				IncludeOutputs: includeOutputs,
				IncludeContext: includeContext,
				Seq:            max(end, 2),
			},
		})
		if err != nil {
			return err
		}
		envBytes := jsonByteLen(map[string]any{
			"schemaVersion": 1,
			"session":       sessSummary,
			"page": map[string]any{
				"order":       "oldest_first",
				"fromSeq":     int64(start),
				"toSeq":       int64(end),
				"headSeq":     int64(frozenHead),
				"nextFromSeq": &placeholderNext,
				"nextCursor":  &placeholderCur,
				"hasMore":     true,
			},
			"items": []map[string]any{},
		})
		availBytes := max(maxSeqReadBytes-envBytes, 0)

		items := []map[string]any{}
		usedBytes := 0
		curInstr := ""
		hasCurInstr := false
		if includeContext && resumed == nil {
			baseCtx, err := resolveRangeContext(ctx, br, o, a.Session, start, frozenHead)
			if err != nil {
				return err
			}
			curInstr = baseCtx.instructions
			hasCurInstr = true
			if baseItem := baselineContextItem(baseCtx, start-1); baseItem != nil {
				capItemToFit(baseItem, availBytes)
				items = append(items, baseItem)
				usedBytes += itemSliceBytes([]map[string]any{baseItem})
			}
		}

		var nextSeq kernel.Seq
		lastSeq := start - 1
		if resumed != nil && curSeq > start {
			lastSeq = curSeq - 1
		}

		if start <= end {
			needResumeValidate := resumed != nil
			scanned := 0
			err = eachPhysical(ctx, br, o, a.Session, curSeq, end, func(e convdomain.PhysicalEntry) (bool, error) {
				if needResumeValidate {
					if e.Ref.Seq != curSeq {
						return false, convapp.ErrBadCursor
					}
					needResumeValidate = false
				}
				scanned++
				var entryItems []map[string]any
				if includeContext {
					if ccs := rangeContextChangeItems(e, &curInstr, &hasCurInstr); len(ccs) > 0 {
						entryItems = ccs
					} else {
						entryItems = seqEntryItems(e, includeOutputs, maxChars)
					}
				} else {
					entryItems = seqEntryItems(e, includeOutputs, maxChars)
				}
				if len(entryItems) > 0 {
					entryItems = fitItemsToBudget(entryItems, availBytes, e.Ref.Seq)
					eb := itemSliceBytes(entryItems)
					if len(items) > 0 && usedBytes+eb > availBytes {
						nextSeq = e.Ref.Seq
						return true, nil
					}
					items = append(items, entryItems...)
					usedBytes += eb
				}
				lastSeq = e.Ref.Seq
				if scanned >= maxSeqReadEntries && e.Ref.Seq < end {
					nextSeq = e.Ref.Seq + 1
					return true, nil
				}
				return false, nil
			})
			if err != nil {
				return err
			}
			if needResumeValidate {
				return convapp.ErrBadCursor
			}
		}

		var (
			nextCursorStr *string
			nextFromSeq   *int64
		)
		if nextSeq > 0 {
			tok, err := kernel.EncodePageCursor(sessionCursor{
				Owner:   o,
				Session: a.Session,
				Range: &seqRangeCursor{
					FrozenHead:     frozenHead,
					FromSeq:        start,
					ToSeq:          end,
					MaxChars:       maxChars,
					IncludeOutputs: includeOutputs,
					IncludeContext: includeContext,
					Seq:            nextSeq,
				},
			})
			if err != nil {
				return err
			}
			nextCursorStr = &tok
			// Only expose nextFromSeq when at least one seq in [start..end]
			// advanced; if only baseline context fit, nextSeq == start so
			// callers must continue via nextCursor to avoid repeating baseline.
			if nextSeq > start {
				ns := int64(nextSeq)
				nextFromSeq = &ns
			}
		}
		result = map[string]any{
			"schemaVersion": 1,
			"session":       sessSummary,
			"page": map[string]any{
				"order":       "oldest_first",
				"fromSeq":     int64(start),
				"toSeq":       int64(max(lastSeq, 0)),
				"headSeq":     int64(frozenHead),
				"nextFromSeq": nextFromSeq,
				"nextCursor":  nextCursorStr,
				"hasMore":     nextSeq > 0,
			},
			"items": items,
		}
		return enforceResultLimit(result)
	})
	return result, err
}

func seqEntryItems(e convdomain.PhysicalEntry, includeOutputs bool, maxChars int) []map[string]any {
	node, ok := e.Entry.(wire.Node)
	if !ok || node.Superseded || node.Role == wire.RoleInjection || wire.IsContextEntry(node) {
		return nil
	}
	out := nodeItems(node, includeOutputs, maxChars)
	at := ""
	if !e.At.IsZero() {
		at = e.At.UTC().Format(time.RFC3339)
	}
	for _, m := range out {
		m["seq"] = int64(e.Ref.Seq)
		if at != "" {
			m["at"] = at
		}
	}
	return out
}

func jsonByteLen(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}

func itemSliceBytes(items []map[string]any) int {
	if len(items) == 0 {
		return 0
	}
	return jsonByteLen(items) + 1
}

func enforceResultLimit(result map[string]any) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if len(raw) > toolsdomain.ResultLimit {
		return fmt.Errorf("run: ReadSession page exceeded ResultLimit (%d > %d)", len(raw), toolsdomain.ResultLimit)
	}
	return nil
}

func omittedMarker(seq kernel.Seq, count int) map[string]any {
	m := map[string]any{"type": "omitted", "count": count}
	if seq > 0 {
		m["seq"] = int64(seq)
	}
	return m
}

// fitItemsToBudget caps item string/metadata fields to fit budget bytes; if a
// single entry still exceeds budget (for example hundreds of parallel tool
// calls in one seq), it drops tail items and appends an {"type":"omitted"}
// summary marker so the page always stays within ResultLimit.
func fitItemsToBudget(items []map[string]any, budget int, seq kernel.Seq) []map[string]any {
	if len(items) == 0 || jsonByteLen(items) <= budget {
		return items
	}
	capItemsToFit(items, budget)
	if jsonByteLen(items) <= budget {
		return items
	}
	lo, hi := 0, len(items)-1
	best := 0
	for lo <= hi {
		mid := lo + (hi-lo)/2
		cand := make([]map[string]any, mid+1)
		copy(cand, items[:mid])
		cand[mid] = omittedMarker(seq, len(items)-mid)
		if jsonByteLen(cand) <= budget {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	out := make([]map[string]any, best+1)
	copy(out, items[:best])
	out[best] = omittedMarker(seq, len(items)-best)
	return out
}

// capItemsToFit ensures a slice of items marshals within budget bytes by
// truncating oversized string fields via previewField on UTF-8 rune boundaries.
func capItemsToFit(items []map[string]any, budget int) {
	if len(items) == 0 || jsonByteLen(items) <= budget {
		return
	}
	perItem := max(budget/len(items), 256)
	for _, item := range items {
		capItemToFit(item, perItem)
	}
	for range 8 {
		cur := jsonByteLen(items)
		if cur <= budget {
			return
		}
		var bestIdx int
		var bestKey string
		var bestBytes int
		for i, item := range items {
			for _, k := range truncatableItemFields {
				if s, ok := item[k].(string); ok && len(s) > 0 {
					if n := jsonByteLen(s); n > bestBytes {
						bestIdx, bestKey, bestBytes = i, k, n
					}
				}
			}
		}
		if bestKey == "" || bestBytes <= 32 {
			return
		}
		shrinkField(items[bestIdx], bestKey, bestBytes, cur-budget+64)
	}
}

func capItemToFit(item map[string]any, budget int) {
	if jsonByteLen(item) <= budget {
		return
	}
	if src, has := item["source"]; has && jsonByteLen(src) > budget/3 {
		item["source"] = map[string]any{"truncated": true}
		if jsonByteLen(item) <= budget {
			return
		}
	}
	if srcs, has := item["sources"]; has && jsonByteLen(srcs) > budget/3 {
		delete(item, "sources")
		item["sourcesTruncated"] = true
		if jsonByteLen(item) <= budget {
			return
		}
	}
	if ref, has := item["output_ref"]; has && jsonByteLen(ref) > budget/3 {
		item["output_ref"] = map[string]any{"truncated": true}
		if jsonByteLen(item) <= budget {
			return
		}
	}
	for range 8 {
		cur := jsonByteLen(item)
		if cur <= budget {
			return
		}
		var bestKey string
		var bestBytes int
		for _, k := range truncatableItemFields {
			if s, ok := item[k].(string); ok && len(s) > 0 {
				if n := jsonByteLen(s); n > bestBytes {
					bestKey, bestBytes = k, n
				}
			}
		}
		if bestKey == "" || bestBytes <= 32 {
			return
		}
		shrinkField(item, bestKey, bestBytes, cur-budget+64)
	}
}

func shrinkField(item map[string]any, key string, fieldBytes, excess int) {
	s, _ := item[key].(string)
	runes := utf8.RuneCountInString(s)
	if runes == 0 {
		return
	}
	origLen, hasOrig := item[key+"Length"]
	targetBytes := max(fieldBytes-excess, 16)
	nextRunes := runes * targetBytes / max(fieldBytes, 1)
	if nextRunes >= runes {
		nextRunes = runes / 2
	}
	previewField(item, key, s, max(nextRunes, 0))
	if hasOrig {
		item[key+"Length"] = origLen
		item[key+"Truncated"] = true
	}
}
