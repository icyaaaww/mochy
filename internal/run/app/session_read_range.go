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

var paginatableItemFields = []string{"text", "output", "arguments", "instructions", "question"}

func (s SessionReads) readSeqRange(ctx context.Context, o kernel.OwnerID, a ReadSessionOptions, resumed *seqRangeCursor, maxChars int) (map[string]any, error) {
	var result map[string]any
	err := s.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
		result = nil
		entry, err := s.Activity.Branch(sn, o, a.Session)
		if err != nil {
			return err
		}
		if entry == nil {
			return convdomain.ErrBranchNotFound
		}
		work, branches, err := s.Exec.SessionBranchAt(sn, a.Session)
		if err != nil {
			return err
		}
		if !work.Background {
			wakes, err := s.pendingSessionWork(sn, o, branches)
			if err != nil {
				return err
			}
			work.Background = len(wakes) > 0
		}
		br := s.Conversation.ReadBind(sn).Branches()
		v, err := br.WriteView(ctx, a.Session)
		if err != nil {
			return err
		}
		if v.Authorize(o) != nil {
			return convdomain.ErrBranchNotFound
		}

		var (
			frozenHead     kernel.Seq
			start          kernel.Seq
			end            kernel.Seq
			includeOutputs bool
			includeContext bool
			phase          seqCursorPhase
			curSeq         kernel.Seq
			itemIdx        int
			byteOff        int
			charTarget     string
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
			phase = resumed.Phase
			curSeq = resumed.Seq
			itemIdx = resumed.ItemIndex
			byteOff = resumed.ByteOffset
			charTarget = resumed.CharTarget
		} else {
			frozenHead = v.Head
			start = max(kernel.Seq(*a.FromSeq), 2)
			end = frozenHead
			if a.ToSeq != nil && *a.ToSeq > 0 && kernel.Seq(*a.ToSeq) < end {
				end = kernel.Seq(*a.ToSeq)
			}
			includeOutputs = a.IncludeOutputs
			includeContext = a.IncludeContext
			phase = seqPhaseItems
			if includeContext {
				phase = seqPhaseContext
			}
			curSeq = start
		}

		sessSummary := summary(*entry, work)
		placeholderNext := int64(end + 1)
		placeholderCur := sessionCursor{
			Owner:   o,
			Session: a.Session,
			Range: &seqRangeCursor{
				FrozenHead:     frozenHead,
				FromSeq:        start,
				ToSeq:          end,
				MaxChars:       maxChars,
				IncludeOutputs: includeOutputs,
				IncludeContext: includeContext,
				Phase:          seqPhaseItems,
				Seq:            max(end, 2),
				ItemIndex:      999,
				ByteOffset:     999_999,
				CharTarget:     "leading_context",
			},
		}.encode()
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
			"context": map[string]any{},
			"items":   []map[string]any{},
		})
		availBytes := max(maxSeqReadBytes-envBytes, 1024)

		var (
			baseCtx  rangeBaselineContext
			curInstr string
			ctxObj   map[string]any
		)
		if includeContext {
			baseCtx, err = resolveRangeContext(ctx, br, o, a.Session, start, end, frozenHead)
			if err != nil {
				return err
			}
			curInstr = baseCtx.instructions
		}

		usedBytes := 0
		var nextCur *seqRangeCursor
		mkCur := func(ph seqCursorPhase, seq kernel.Seq, idx, off int, target string) *seqRangeCursor {
			return &seqRangeCursor{
				FrozenHead:     frozenHead,
				FromSeq:        start,
				ToSeq:          end,
				MaxChars:       maxChars,
				IncludeOutputs: includeOutputs,
				IncludeContext: includeContext,
				Phase:          ph,
				Seq:            seq,
				ItemIndex:      idx,
				ByteOffset:     off,
				CharTarget:     target,
			}
		}

		if phase == seqPhaseContext {
			if resumed != nil && byteOff > 0 {
				var targetStr string
				switch charTarget {
				case "instructions":
					targetStr = baseCtx.instructions
				case "leading_context":
					targetStr = baseCtx.leadingContext
				}
				if byteOff >= len(targetStr) {
					return convapp.ErrBadCursor
				}
			}
			if baseCtx.instructions != "" || baseCtx.leadingContext != "" {
				ctxObj, usedBytes, nextCur = emitRangeContextPage(
					baseCtx, byteOff, charTarget, availBytes, mkCur,
				)
			}
			if nextCur == nil {
				phase = seqPhaseItems
				curSeq = start
				itemIdx = 0
				byteOff = 0
				charTarget = ""
			}
		}

		items := []map[string]any{}
		lastSeq := start - 1
		if resumed != nil && curSeq > start {
			lastSeq = curSeq - 1
		}

		if phase == seqPhaseItems && nextCur == nil && start <= end {
			if includeContext && curSeq > start {
				curInstr, err = replayRangeInstructions(ctx, br, o, a.Session, start, curSeq-1, baseCtx.hoistedRef, curInstr)
				if err != nil {
					return err
				}
			}
			seenAskCalls := map[string]bool{}
			askCache := &askQuestionCache{}
			askBeforeSeq := curSeq - 1
			needResumeValidate := resumed != nil && resumed.Phase == seqPhaseItems
			scanned := 0
			for cur := curSeq; cur <= end && nextCur == nil; {
				chunkEnd := min(cur+seqReadPageSize-1, end)
				sl, err := br.ReadPhysicalRange(ctx, o, a.Session, cur, chunkEnd)
				if err != nil {
					return err
				}
				if len(sl.Entries) == 0 {
					if needResumeValidate {
						return convapp.ErrBadCursor
					}
					break
				}
				for _, e := range sl.Entries {
					if needResumeValidate && e.Ref.Seq != curSeq {
						return convapp.ErrBadCursor
					}
					scanned++
					var entryItems []map[string]any
					if includeContext {
						if baseCtx.hoistedRef != (wire.NodeRef{}) && e.Ref == baseCtx.hoistedRef {
							entryItems = nil
						} else if ccs := rangeContextChangeItems(e, &curInstr); len(ccs) > 0 {
							entryItems = ccs
						} else {
							entryItems = seqEntryItems(e, includeOutputs, maxChars)
						}
					} else {
						entryItems = seqEntryItems(e, includeOutputs, maxChars)
					}
					if err := enrichAskQuestionItems(ctx, br, o, a.Session, askBeforeSeq, seenAskCalls, askCache, entryItems, maxChars); err != nil {
						return err
					}

					if needResumeValidate {
						needResumeValidate = false
						if itemIdx > 0 || byteOff > 0 {
							if itemIdx >= len(entryItems) {
								return convapp.ErrBadCursor
							}
							if byteOff > 0 {
								orig, ok := entryItems[itemIdx][charTarget].(string)
								if !ok || byteOff >= len(orig) {
									return convapp.ErrBadCursor
								}
							}
						}
					}

					startIdx := itemIdx
					itemIdx = 0
					for idx := startIdx; idx < len(entryItems); idx++ {
						item := entryItems[idx]
						if byteOff > 0 && charTarget != "" {
							budget := max(availBytes-usedBytes, 256)
							capSecondaryItemFields(item, charTarget, budget)
							nextOff, more := sliceItemFieldToFit(item, charTarget, byteOff, budget)
							ib := itemSliceBytes([]map[string]any{item})
							items = append(items, item)
							usedBytes += ib
							lastSeq = e.Ref.Seq
							if more {
								nextCur = mkCur(seqPhaseItems, e.Ref.Seq, idx, nextOff, charTarget)
								break
							}
							byteOff, charTarget = 0, ""
							continue
						}

						ib := itemSliceBytes([]map[string]any{item})
						if (len(items) > 0 || len(ctxObj) > 0) && usedBytes+ib > availBytes {
							nextCur = mkCur(seqPhaseItems, e.Ref.Seq, idx, 0, "")
							break
						}
						if len(items) == 0 && len(ctxObj) == 0 && ib > availBytes {
							target := largestItemField(item)
							if target != "" {
								capSecondaryItemFields(item, target, availBytes)
								nextOff, more := sliceItemFieldToFit(item, target, 0, availBytes)
								items = append(items, item)
								usedBytes += itemSliceBytes([]map[string]any{item})
								lastSeq = e.Ref.Seq
								if more {
									nextCur = mkCur(seqPhaseItems, e.Ref.Seq, idx, nextOff, target)
									break
								}
								continue
							}
						}
						items = append(items, item)
						usedBytes += ib
						lastSeq = e.Ref.Seq
					}
					if nextCur != nil {
						break
					}
					if len(entryItems) == 0 {
						lastSeq = e.Ref.Seq
					}
					if scanned >= maxSeqReadEntries && e.Ref.Seq < end {
						nextCur = mkCur(seqPhaseItems, e.Ref.Seq+1, 0, 0, "")
						break
					}
				}
				if sl.ToSeq >= end || sl.ToSeq >= sl.Head {
					break
				}
				cur = sl.ToSeq + 1
			}
		}

		var nextCursorStr *string
		if nextCur != nil {
			tok := sessionCursor{Owner: o, Session: a.Session, Range: nextCur}.encode()
			nextCursorStr = &tok
		}
		var nextFromSeq *int64
		if nextCur != nil && nextCur.Phase == seqPhaseItems && nextCur.ItemIndex == 0 && nextCur.ByteOffset == 0 {
			ns := int64(nextCur.Seq)
			nextFromSeq = &ns
		}
		pageObj := map[string]any{
			"order":       "oldest_first",
			"fromSeq":     int64(start),
			"toSeq":       int64(max(lastSeq, 0)),
			"headSeq":     int64(frozenHead),
			"nextFromSeq": nextFromSeq,
			"nextCursor":  nextCursorStr,
			"hasMore":     nextCur != nil,
		}
		result = map[string]any{
			"schemaVersion": 1,
			"session":       sessSummary,
			"page":          pageObj,
			"items":         items,
		}
		if len(ctxObj) > 0 {
			result["context"] = ctxObj
		}
		raw, merr := json.Marshal(result)
		if merr != nil {
			return merr
		}
		if len(raw) > toolsdomain.ResultLimit {
			return fmt.Errorf("run: ReadSession page exceeded ResultLimit (%d > %d)", len(raw), toolsdomain.ResultLimit)
		}
		return nil
	})
	return result, err
}

func enrichAskQuestionItems(
	ctx context.Context,
	br convapp.BranchRepo,
	o kernel.OwnerID,
	b kernel.BranchID,
	beforeSeq kernel.Seq,
	seenAskCalls map[string]bool,
	cache *askQuestionCache,
	entryItems []map[string]any,
	maxChars int,
) error {
	for _, item := range entryItems {
		typ, _ := item["type"].(string)
		name, _ := item["name"].(string)
		if name != "AskUserQuestion" {
			continue
		}
		callID, _ := item["call_id"].(string)
		switch typ {
		case "tool_call":
			if callID != "" {
				seenAskCalls[callID] = true
			}
		case "tool_result":
			if callID != "" && !seenAskCalls[callID] {
				q, ok, err := cache.lookup(ctx, br, o, b, beforeSeq, callID)
				if err != nil {
					return err
				}
				if ok && q != "" {
					previewField(item, "question", q, maxChars)
				}
			}
		}
	}
	return nil
}

func emitRangeContextPage(
	base rangeBaselineContext,
	startOff int,
	startTarget string,
	availBytes int,
	mkCur func(seqCursorPhase, kernel.Seq, int, int, string) *seqRangeCursor,
) (ctxObj map[string]any, usedBytes int, nextCur *seqRangeCursor) {
	ctxObj = map[string]any{}
	if (startTarget == "" || startTarget == "instructions") && base.instructions != "" {
		off := 0
		if startTarget == "instructions" {
			off = startOff
		}
		chunk, nextOff, more := fitStringField(ctxObj, "instructions", base.instructions, off, availBytes)
		ctxObj["instructions"] = chunk
		if off > 0 {
			ctxObj["instructionsByteOffset"] = off
		}
		if more {
			ctxObj["instructionsTruncated"] = true
			ctxObj["instructionsLength"] = utf8.RuneCountInString(base.instructions)
			return ctxObj, jsonByteLen(ctxObj), mkCur(seqPhaseContext, 0, 0, nextOff, "instructions")
		}
		usedBytes = jsonByteLen(ctxObj)
		startTarget, startOff = "leading_context", 0
	}
	if (startTarget == "" || startTarget == "leading_context") && base.leadingContext != "" {
		off := 0
		if startTarget == "leading_context" {
			off = startOff
		}
		if len(ctxObj) > 0 && availBytes-usedBytes < 512 {
			return ctxObj, usedBytes, mkCur(seqPhaseContext, 0, 0, off, "leading_context")
		}
		chunk, nextOff, more := fitStringField(ctxObj, "leading_context", base.leadingContext, off, availBytes)
		ctxObj["leading_context"] = chunk
		if off > 0 {
			ctxObj["leading_contextByteOffset"] = off
		}
		if more {
			ctxObj["leading_contextTruncated"] = true
			ctxObj["leading_contextLength"] = utf8.RuneCountInString(base.leadingContext)
			return ctxObj, jsonByteLen(ctxObj), mkCur(seqPhaseContext, 0, 0, nextOff, "leading_context")
		}
		usedBytes = jsonByteLen(ctxObj)
	}
	return ctxObj, usedBytes, nil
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

func largestItemField(item map[string]any) string {
	var bestKey string
	var bestLen int
	for _, k := range paginatableItemFields {
		if s, ok := item[k].(string); ok {
			if n := jsonByteLen(s); n > bestLen {
				bestKey, bestLen = k, n
			}
		}
	}
	return bestKey
}

// capSecondaryItemFields ensures non-target fields on an oversized item never
// consume the page budget needed to paginate target cleanly.
func capSecondaryItemFields(item map[string]any, target string, budget int) {
	probe := make(map[string]any, len(item))
	for k, v := range item {
		if k != target {
			probe[k] = v
		}
	}
	if jsonByteLen(probe) <= budget-512 {
		return
	}
	capPerField := max(budget/3, 512)
	for _, k := range paginatableItemFields {
		if k == target {
			continue
		}
		s, ok := item[k].(string)
		if !ok || jsonByteLen(s) <= capPerField {
			continue
		}
		chunk, _, more := fitStringField(map[string]any{}, k, s, 0, capPerField)
		item[k] = chunk
		if more {
			item[k+"Truncated"] = true
			if _, hasLen := item[k+"Length"]; !hasLen {
				item[k+"Length"] = utf8.RuneCountInString(s)
			}
		}
	}
	if _, hasSource := item["source"]; hasSource {
		delete(probe, "source")
		if jsonByteLen(item["source"]) > budget/3 {
			item["source"] = map[string]any{"truncated": true}
		}
	}
}

// fitStringField returns a UTF-8 rune-aligned slice of s starting at byteOff
// such that setting obj[key] = chunk (plus metadata keys) fits within budget
// marshaled JSON bytes.
func fitStringField(obj map[string]any, key, s string, byteOff, budget int) (chunk string, nextOff int, more bool) {
	if byteOff < 0 {
		byteOff = 0
	}
	if byteOff >= len(s) {
		return "", len(s), false
	}
	// Align byteOff forward to a valid UTF-8 rune start.
	for byteOff < len(s) && !utf8.RuneStart(s[byteOff]) {
		byteOff++
	}
	rem := s[byteOff:]
	// Account for container overhead + metadata flags.
	probe := make(map[string]any, len(obj)+3)
	for k, v := range obj {
		probe[k] = v
	}
	probe[key] = ""
	probe[key+"Truncated"] = true
	probe[key+"Length"] = utf8.RuneCountInString(s)
	if byteOff > 0 {
		probe[key+"ByteOffset"] = byteOff
	}
	overhead := jsonByteLen(probe)
	room := max(budget-overhead, 64)

	// Binary search on UTF-8 rune boundaries in rem. Since jsonByteLen(rem) > room
	// is checked first, len(rem) >= 1 and hi = len(rem)-1 keeps rem[mid] in bounds.
	if jsonByteLen(rem) <= room {
		return rem, len(s), false
	}
	lo, hi := 0, len(rem)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		for mid > lo && !utf8.RuneStart(rem[mid]) {
			mid--
		}
		if mid == lo {
			break
		}
		if jsonByteLen(rem[:mid]) <= room {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		// Always advance at least 1 rune so pagination makes strict progress.
		_, sz := utf8.DecodeRuneInString(rem)
		lo = sz
	}
	chunk = rem[:lo]
	nextOff = byteOff + lo
	return chunk, nextOff, nextOff < len(s)
}

func sliceItemFieldToFit(item map[string]any, key string, byteOff, budget int) (nextOff int, more bool) {
	orig, _ := item[key].(string)
	chunk, nextOff, more := fitStringField(item, key, orig, byteOff, budget)
	if _, hasLen := item[key+"Length"]; !hasLen {
		item[key+"Length"] = utf8.RuneCountInString(orig)
	}
	item[key] = chunk
	if byteOff > 0 {
		item[key+"ByteOffset"] = byteOff
	}
	item[key+"Truncated"] = more
	return nextOff, more
}
