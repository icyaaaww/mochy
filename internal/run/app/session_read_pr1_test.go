package app_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/delegatetool"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	"time"
)

func seedRawEntries(t *testing.T, d fx, own kernel.OwnerID, branch kernel.BranchID, entries []wire.Entry) kernel.Seq {
	t.Helper()
	ctx := t.Context()
	tree := kernel.TreeID("t-" + string(branch))
	held, release := d.DB.Process().Hold(ctx, kernel.WriterKey(branch))
	defer release()
	var head kernel.Seq = 1
	if err := d.DB.InTx(held, func(ctx context.Context, tx store.Tx) error {
		head = 1
		l := d.Stores.Activity.Begin(tx)
		conv := d.Stores.Conversation.Bind(tx, convapp.Listed{List: l, Clock: d.Clock})
		if err := convapp.NewOpenRoot().Do(ctx, conv, own, tree, branch, d.Clock.Now()); err != nil {
			return err
		}
		if len(entries) > 0 {
			lease, err := conv.Leases().Acquire(ctx, kernel.WriterKey(branch))
			if err != nil {
				return err
			}
			_, h, err := convapp.NewAppendEntries().Do(ctx, conv, branch, 1, &lease, entries)
			if err != nil {
				return err
			}
			head = h
			if err := conv.Leases().Release(ctx, lease); err != nil {
				return err
			}
		}
		return l.Flush(ctx)
	}); err != nil {
		t.Fatalf("seedRawEntries(%s): %v", branch, err)
	}
	return head
}

func appendRawEntries(t *testing.T, d fx, branch kernel.BranchID, expectedHead kernel.Seq, entries []wire.Entry) kernel.Seq {
	t.Helper()
	ctx := t.Context()
	held, release := d.DB.Process().Hold(ctx, kernel.WriterKey(branch))
	defer release()
	head := expectedHead
	if err := d.DB.InTx(held, func(ctx context.Context, tx store.Tx) error {
		head = expectedHead
		l := d.Stores.Activity.Begin(tx)
		conv := d.Stores.Conversation.Bind(tx, convapp.Listed{List: l, Clock: d.Clock})
		lease, err := conv.Leases().Acquire(ctx, kernel.WriterKey(branch))
		if err != nil {
			return err
		}
		_, h, err := convapp.NewAppendEntries().Do(ctx, conv, branch, expectedHead, &lease, entries)
		if err != nil {
			return err
		}
		head = h
		if err := conv.Leases().Release(ctx, lease); err != nil {
			return err
		}
		return l.Flush(ctx)
	}); err != nil {
		t.Fatalf("appendRawEntries(%s): %v", branch, err)
	}
	return head
}

func forkRawEntries(t *testing.T, d fx, own kernel.OwnerID, parent kernel.BranchID, atNode kernel.NodeID, child kernel.BranchID, entries []wire.Entry) kernel.Seq {
	t.Helper()
	ctx := t.Context()
	held, release := d.DB.Process().Hold(ctx, kernel.WriterKey(child))
	defer release()
	var head kernel.Seq = 1
	if err := d.DB.InTx(held, func(ctx context.Context, tx store.Tx) error {
		head = 1
		l := d.Stores.Activity.Begin(tx)
		conv := d.Stores.Conversation.Bind(tx, convapp.Listed{List: l, Clock: d.Clock})
		if _, _, err := convapp.NewForkBranch().Do(ctx, conv, convapp.ForkInput{
			Owner:  own,
			Parent: parent,
			At:     atNode,
			Kind:   wire.BranchUser,
			Child:  child,
			Time:   d.Clock.Now(),
		}); err != nil {
			return err
		}
		if len(entries) > 0 {
			lease, err := conv.Leases().Acquire(ctx, kernel.WriterKey(child))
			if err != nil {
				return err
			}
			_, h, err := convapp.NewAppendEntries().Do(ctx, conv, child, 1, &lease, entries)
			if err != nil {
				return err
			}
			head = h
			if err := conv.Leases().Release(ctx, lease); err != nil {
				return err
			}
		}
		return l.Flush(ctx)
	}); err != nil {
		t.Fatalf("forkRawEntries(%s -> %s): %v", parent, child, err)
	}
	return head
}

// Opaque sessionCursor freezes FrozenHead + options, continues oversized CJK
// messages losslessly across UTF-8 rune-aligned ByteOffset pages, keeps every
// marshaled page <= ResultLimit, and rejects tampered/unbound cursors.
func TestReadSessionOpaqueCursorLosslessPaginationFrozenHeadAndTamperRejection(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		ctx := t.Context()
		own := p1.Owner
		br := kernel.BranchID("b-cursor-lossless")
		hugeCJK := "START_CJK_" + strings.Repeat("中", 14000) + "_END_CJK" // ~42KB UTF-8
		head := seedRawEntries(t, d, own, br, []wire.Entry{
			wire.Node{ID: "m1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: hugeCJK}}},
			wire.Node{ID: "m2", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "reply-2"}}},
			wire.Node{ID: "m3", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "ask-3"}}},
		})
		reads := sessionReads(d)

		from2 := int64(2)
		p1Res, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:        br,
			FromSeq:        &from2,
			IncludeOutputs: true,
		})
		if err != nil {
			t.Fatalf("page 1 read: %v", err)
		}
		raw1, err := json.Marshal(p1Res)
		if err != nil || len(raw1) > toolsdomain.ResultLimit {
			t.Fatalf("page 1 len=%d err=%v (limit=%d)", len(raw1), err, toolsdomain.ResultLimit)
		}
		page1 := p1Res["page"].(map[string]any)
		frozenHead := page1["headSeq"].(int64)
		nextCurPtr := page1["nextCursor"].(*string)
		if nextCurPtr == nil || *nextCurPtr == "" {
			t.Fatalf("expected non-empty nextCursor after oversized CJK item, page=%+v", page1)
		}

		// Append NEW messages AFTER page 1: FrozenHead must remain frozen so
		// cursor continuation never drifts onto post-freeze appends!
		appendRawEntries(t, d, br, head, []wire.Entry{
			wire.Node{ID: "m-post-freeze", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "POST_FREEZE_DO_NOT_SEE"}}},
		})

		var rebuiltCJK strings.Builder
		var seenTexts []string
		collect := func(res map[string]any) {
			for _, m := range res["items"].([]map[string]any) {
				txt, _ := m["text"].(string)
				if !utf8.ValidString(txt) {
					t.Fatalf("invalid UTF-8 in paginated chunk")
				}
				if m["seq"].(int64) == 2 {
					rebuiltCJK.WriteString(txt)
				} else {
					seenTexts = append(seenTexts, txt)
				}
			}
		}
		collect(p1Res)

		cur := *nextCurPtr
		pages := 1
		for cur != "" {
			pages++
			if pages > 10 {
				t.Fatalf("cursor loop did not terminate after %d pages", pages)
			}
			res, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
				Session: br,
				Cursor:  cur,
			})
			if err != nil {
				t.Fatalf("page %d cursor read: %v", pages, err)
			}
			raw, err := json.Marshal(res)
			if err != nil || len(raw) > toolsdomain.ResultLimit {
				t.Fatalf("page %d len=%d err=%v", pages, len(raw), err)
			}
			pg := res["page"].(map[string]any)
			if pg["headSeq"].(int64) != frozenHead {
				t.Fatalf("page %d headSeq=%v drifted from frozenHead=%d", pages, pg["headSeq"], frozenHead)
			}
			collect(res)
			if np := pg["nextCursor"].(*string); np != nil {
				cur = *np
			} else {
				cur = ""
			}
		}

		if rebuiltCJK.String() != hugeCJK {
			t.Fatalf("lossless CJK reconstruction mismatch: got %d bytes, want %d bytes", rebuiltCJK.Len(), len(hugeCJK))
		}
		if len(seenTexts) != 2 || seenTexts[0] != "reply-2" || seenTexts[1] != "ask-3" {
			t.Fatalf("seenTexts = %q, want [reply-2 ask-3] (must exclude post-freeze append)", seenTexts)
		}

		// Tamper & binding rejection checks.
		if _, err := reads.Read(ctx, p2.Owner, runapp.ReadSessionOptions{Session: br, Cursor: *nextCurPtr}); !errors.Is(err, convapp.ErrBadCursor) {
			t.Fatalf("foreign owner cursor err = %v, want ErrBadCursor", err)
		}
		if _, err := reads.Read(ctx, own, runapp.ReadSessionOptions{Session: "b-other", Cursor: *nextCurPtr}); !errors.Is(err, convapp.ErrBadCursor) {
			t.Fatalf("wrong session cursor err = %v, want ErrBadCursor", err)
		}
		one := 1
		if _, err := reads.Read(ctx, own, runapp.ReadSessionOptions{Session: br, Cursor: *nextCurPtr, TurnLimit: &one}); err == nil {
			t.Fatal("mixing seq-range cursor with turnLimit must fail")
		}
		encodeRaw := func(m map[string]any) string {
			b, _ := json.Marshal(m)
			return base64.RawURLEncoding.EncodeToString(b)
		}
		tampered := []struct {
			name string
			raw  string
		}{
			{"invalid-base64", "!!!not-base64!!!"},
			{"unknown-field", encodeRaw(map[string]any{"owner": own, "session": br, "extra": 1, "range": map[string]any{"frozen_head": 4, "from_seq": 2, "to_seq": 4, "phase": "items", "seq": 2}})},
			{"negative-byte-offset", encodeRaw(map[string]any{"owner": own, "session": br, "range": map[string]any{"frozen_head": 4, "from_seq": 2, "to_seq": 4, "phase": "items", "seq": 2, "byte_offset": -5, "char_target": "text"}})},
			{"unknown-phase", encodeRaw(map[string]any{"owner": own, "session": br, "range": map[string]any{"frozen_head": 4, "from_seq": 2, "to_seq": 4, "phase": "bogus", "seq": 2}})},
			{"unknown-char-target", encodeRaw(map[string]any{"owner": own, "session": br, "range": map[string]any{"frozen_head": 4, "from_seq": 2, "to_seq": 4, "phase": "items", "seq": 2, "byte_offset": 10, "char_target": "evil"}})},
			{"to-gt-frozen-head", encodeRaw(map[string]any{"owner": own, "session": br, "range": map[string]any{"frozen_head": 4, "from_seq": 2, "to_seq": 9, "phase": "items", "seq": 2}})},
			{"offset-without-target", encodeRaw(map[string]any{"owner": own, "session": br, "range": map[string]any{"frozen_head": 4, "from_seq": 2, "to_seq": 4, "phase": "items", "seq": 2, "byte_offset": 10}})},
		}
		for _, tc := range tampered {
			if _, err := reads.Read(ctx, own, runapp.ReadSessionOptions{Session: br, Cursor: tc.raw}); !errors.Is(err, convapp.ErrBadCursor) {
				t.Errorf("tampered cursor %s err = %v, want ErrBadCursor", tc.name, err)
			}
		}
	})
}

// IncludeContext folds ancestor ContextEpoch/ContextDelta via FoldContext,
// hoists Turn-1 epochs without duplicating them in items (skipping
// legacy_baseline and suppressing hoisting when a prior model/tool turn
// precedes a fork), strips MemoryFragments, redacts secrets, and paginates
// oversized baseline context losslessly.
func TestReadSessionIncludeContextFoldHoistMemoryStripAndFork(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		ctx := t.Context()
		own := p1.Owner
		reads := sessionReads(d)
		apiKey := "sk-" + "Ab3dEf6hIj9k" + "LmNoPqRsTuVwXyZ0123456"

		// 1. Turn-1 hoist + MemoryFragments stripped + secret redaction + inline context_change.
		br1 := kernel.BranchID("b-ctx-turn1")
		updatedInstr := "UPDATED_PROMPT_2"
		seedRawEntries(t, d, own, br1, []wire.Entry{
			wire.Node{ID: "u1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "first question"}}},
			wire.ContextEpochEntry{
				ContextEpoch: wire.ContextEpoch{
					Instructions:    "SYSTEM_PROMPT_1 key=" + apiKey,
					MemoryFragments: []string{"MEMORY_SELF_LOOP_MUST_BE_STRIPPED"},
					Reason:          wire.EpochReasonInitial,
				},
				Text: "LEADING_CTX_1",
			},
			wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "first answer"}}},
			wire.ContextDeltaEntry{
				ContextDelta: wire.ContextDelta{SetInstructions: &updatedInstr},
				Text:         `DELTA_NOTE password="delta-secret-val"`,
			},
			wire.Node{ID: "u2", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "second question"}}},
		})
		from2 := int64(2)
		res1, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:        br1,
			FromSeq:        &from2,
			IncludeContext: true,
		})
		if err != nil {
			t.Fatalf("read turn1 context: %v", err)
		}
		raw1, _ := json.Marshal(res1)
		body1 := string(raw1)
		if strings.Contains(body1, "MEMORY_SELF_LOOP_MUST_BE_STRIPPED") {
			t.Fatalf("MemoryFragments leaked into ReadSession:\n%s", body1)
		}
		if strings.Contains(body1, apiKey) || strings.Contains(body1, "delta-secret-val") {
			t.Fatalf("secret leaked in IncludeContext output:\n%s", body1)
		}
		ctxMap, ok := res1["context"].(map[string]any)
		if !ok || !strings.Contains(ctxMap["instructions"].(string), "SYSTEM_PROMPT_1") || ctxMap["leading_context"] != "LEADING_CTX_1" {
			t.Fatalf("Turn-1 context header = %+v", ctxMap)
		}
		// Hoisted seq=3 must NOT appear again in items; seq=5 delta MUST appear as context_change.
		var changeSeqs []int64
		for _, m := range res1["items"].([]map[string]any) {
			if m["type"] == "context_change" {
				changeSeqs = append(changeSeqs, m["seq"].(int64))
				if m["instructions"] != updatedInstr || !strings.Contains(m["text"].(string), "[REDACTED_SECRET]") {
					t.Fatalf("unexpected context_change item: %+v", m)
				}
			}
		}
		if len(changeSeqs) != 1 || changeSeqs[0] != 5 {
			t.Fatalf("context_change seqs = %v, want [5] (seq=3 hoisted)", changeSeqs)
		}

		// 2. Sub-branch forked after parent's RoleTool MUST NOT hoist child's ContextEpoch.
		parentBr := kernel.BranchID("b-ctx-tool-parent")
		toolNode := wire.Node{
			ID:    "tr-1",
			Role:  wire.RoleTool,
			Parts: wire.Parts{wire.ToolResult{CallID: "c-1", Name: "Read", Content: "ok"}},
		}
		seedRawEntries(t, d, own, parentBr, []wire.Entry{
			wire.Node{ID: "pu1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "read file"}}},
			wire.Node{ID: "pa1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolCall{CallID: "c-1", Name: "Read", Args: `{}`}}},
			toolNode,
		})
		childBr := kernel.BranchID("b-ctx-tool-child")
		forkRawEntries(t, d, own, parentBr, toolNode.ID, childBr, []wire.Entry{
			wire.Node{ID: "cu1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "child follow-up"}}},
			wire.ContextEpochEntry{
				ContextEpoch: wire.ContextEpoch{Instructions: "CHILD_POST_TOOL_PROMPT", Reason: wire.EpochReasonInitial},
			},
			wire.Node{ID: "ca1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "child reply"}}},
		})
		resFork, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:        childBr,
			FromSeq:        &from2,
			IncludeContext: true,
		})
		if err != nil {
			t.Fatalf("read tool-first fork context: %v", err)
		}
		if _, hasCtx := resFork["context"]; hasCtx {
			t.Fatalf("tool-first fork wrongly hoisted child epoch into baseline context: %+v", resFork["context"])
		}
		foundInline := false
		for _, m := range resFork["items"].([]map[string]any) {
			if m["type"] == "context_change" && m["instructions"] == "CHILD_POST_TOOL_PROMPT" {
				foundInline = true
			}
		}
		if !foundInline {
			t.Fatalf("tool-first fork missing inline context_change: %+v", resFork["items"])
		}

		// 3. Ancestor FoldContext + oversized 45KB baseline instructions paginated via Phase="context".
		bigParentBr := kernel.BranchID("b-ctx-big-parent")
		hugeInstr := "BIG_INSTR_START_" + strings.Repeat("A", 45_000) + "_BIG_INSTR_END"
		lastParentNode := wire.Node{ID: "bpa1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "parent ok"}}}
		seedRawEntries(t, d, own, bigParentBr, []wire.Entry{
			wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Instructions: "ORIGINAL_BASE", Reason: wire.EpochReasonInitial}},
			wire.ContextDeltaEntry{ContextDelta: wire.ContextDelta{SetInstructions: &hugeInstr}},
			wire.Node{ID: "bpu1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "parent msg"}}},
			lastParentNode,
		})
		bigChildBr := kernel.BranchID("b-ctx-big-child")
		forkRawEntries(t, d, own, bigParentBr, lastParentNode.ID, bigChildBr, []wire.Entry{
			wire.Node{ID: "bcu1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "child msg"}}},
		})
		var rebuiltInstr strings.Builder
		var childItems []string
		var cur string
		for pageNum := 1; pageNum <= 8; pageNum++ {
			opts := runapp.ReadSessionOptions{Session: bigChildBr}
			if pageNum == 1 {
				opts.FromSeq = &from2
				opts.IncludeContext = true
			} else {
				opts.Cursor = cur
			}
			res, err := reads.Read(ctx, own, opts)
			if err != nil {
				t.Fatalf("big context page %d: %v", pageNum, err)
			}
			raw, err := json.Marshal(res)
			if err != nil || len(raw) > toolsdomain.ResultLimit {
				t.Fatalf("big context page %d len=%d err=%v", pageNum, len(raw), err)
			}
			if cm, ok := res["context"].(map[string]any); ok {
				if s, ok := cm["instructions"].(string); ok {
					rebuiltInstr.WriteString(s)
				}
			}
			for _, m := range res["items"].([]map[string]any) {
				if s, ok := m["text"].(string); ok {
					childItems = append(childItems, s)
				}
			}
			if np := res["page"].(map[string]any)["nextCursor"].(*string); np != nil {
				cur = *np
			} else {
				cur = ""
				break
			}
		}
		if rebuiltInstr.String() != hugeInstr {
			t.Fatalf("folded oversized instructions mismatch: got %d bytes, want %d bytes", rebuiltInstr.Len(), len(hugeInstr))
		}
		if len(childItems) != 1 || childItems[0] != "child msg" {
			t.Fatalf("child items = %q, want [child msg]", childItems)
		}

		// 4. EpochReasonLegacyBaseline is NEVER hoisted into baseline context.
		legacyBr := kernel.BranchID("b-ctx-legacy-baseline")
		seedRawEntries(t, d, own, legacyBr, []wire.Entry{
			wire.Node{ID: "lu1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "legacy first"}}},
			wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{
				Instructions: "LEGACY_BASELINE_PROMPT",
				Reason:       wire.EpochReasonLegacyBaseline,
			}},
			wire.Node{ID: "la1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "legacy reply"}}},
		})
		resLegacy, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:        legacyBr,
			FromSeq:        &from2,
			IncludeContext: true,
		})
		if err != nil {
			t.Fatalf("read legacy_baseline branch: %v", err)
		}
		if _, hasCtx := resLegacy["context"]; hasCtx {
			t.Fatalf("legacy_baseline epoch was wrongly hoisted into baseline context: %+v", resLegacy["context"])
		}
		foundLegacyInline := false
		for _, m := range resLegacy["items"].([]map[string]any) {
			if m["type"] == "context_change" && m["instructions"] == "LEGACY_BASELINE_PROMPT" {
				foundLegacyInline = true
			}
		}
		if !foundLegacyInline {
			t.Fatalf("legacy_baseline epoch missing as inline context_change: %+v", resLegacy["items"])
		}

		// 5. from_seq > head with includeContext: true returns empty items + valid
		// baseline context rather than ErrBadCursor.
		pastHead := int64(20)
		resPast, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:        br1,
			FromSeq:        &pastHead,
			IncludeContext: true,
		})
		if err != nil {
			t.Fatalf("from_seq > head with includeContext err = %v, want nil", err)
		}
		if items := resPast["items"].([]map[string]any); len(items) != 0 {
			t.Fatalf("from_seq > head items = %+v, want empty", items)
		}
		if cm, ok := resPast["context"].(map[string]any); !ok || cm["instructions"] != updatedInstr {
			t.Fatalf("from_seq > head context = %+v, want %q", resPast["context"], updatedInstr)
		}
	})
}

// Verifies turn.Error redaction on BOTH imported wire.Failure turns (Run == "")
// and real failed executions (Outcome.Reason via Exec.SessionTurnAt).
func TestReadSessionRedactsTurnError(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		ctx := t.Context()
		own := p1.Owner
		apiKey := "sk-" + "Ab3dEf6hIj9k" + "LmNoPqRsTuVwXyZ0123456"
		reads := sessionReads(d)

		// 1. Imported turn (Run == "") with wire.Failure.
		brImp := kernel.BranchID("b-redact-err-imported")
		seedRawEntries(t, d, own, brImp, []wire.Entry{
			wire.Node{ID: "u1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "run it"}}},
			wire.Failure{Run: "", OnNode: "u1", Message: "imported upstream failed with " + apiKey},
		})
		impRes, err := reads.Read(ctx, own, runapp.ReadSessionOptions{Session: brImp})
		if err != nil {
			t.Fatalf("read imported failed turn: %v", err)
		}
		rawImp, _ := json.Marshal(impRes)
		if strings.Contains(string(rawImp), apiKey) || !strings.Contains(string(rawImp), "[REDACTED_SECRET]") {
			t.Fatalf("imported turn.Error leaked secret:\n%s", rawImp)
		}

		// 2. Real failed execution whose Outcome.Reason carries a secret.
		p := admitNew(t, d, "redact-err-exec")
		in := claim(t, d, p.Run.ID, time.Minute)
		failOut := execdomain.Outcome{
			Status:      execdomain.Failed,
			FailureKind: runevent.FailureAuth,
			Reason:      "provider error with " + apiKey,
		}
		if err := d.EndRun(ctx, endPlan(t, d, p.Run.ID, in.Lease, failOut)); err != nil {
			t.Fatalf("EndRun failed: %v", err)
		}
		execRes, err := reads.Read(ctx, owner, runapp.ReadSessionOptions{Session: p.Branch})
		if err != nil {
			t.Fatalf("read real failed exec turn: %v", err)
		}
		rawExec, _ := json.Marshal(execRes)
		if strings.Contains(string(rawExec), apiKey) || !strings.Contains(string(rawExec), "[REDACTED_SECRET]") {
			t.Fatalf("real execution turn.Error leaked secret:\n%s", rawExec)
		}
	})
}

// Real Catalog.Execute with World == nil on BOTH SQLite and PostgreSQL proves
// ReadSession stays strictly <= toolsdomain.ResultLimit (30,000 B) and NEVER
// spills into a 2 KB preview, keeping nextCursor intact across oversized CJK
// items and oversized folded context.
func TestReadSessionRealCatalogExecuteNoWorldNeverSpills(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		ctx := t.Context()
		own := p1.Owner
		br := kernel.BranchID("b-catalog-noworld")
		hugeInstr := "CATALOG_INSTR_" + strings.Repeat("Z", 40_000)
		hugeCJK := "CATALOG_CJK_" + strings.Repeat("汉", 14000)
		seedRawEntries(t, d, own, br, []wire.Entry{
			wire.Node{ID: "cu1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: hugeCJK}}},
			wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Instructions: hugeInstr, Reason: wire.EpochReasonInitial}},
			wire.Node{ID: "ca1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "done"}}},
		})

		reads := sessionReads(d)
		cat, err := toolsapp.RegisterTools(ctx, toolsapp.Deps{}, []toolrt.Tool{delegatetool.ReadSession{Reads: reads}})
		if err != nil {
			t.Fatalf("RegisterTools: %v", err)
		}

		cur := ""
		pages := 0
		for {
			pages++
			if pages > 10 {
				t.Fatalf("Catalog.Execute pagination did not terminate after %d pages", pages)
			}
			var args string
			if cur == "" {
				args = fmt.Sprintf(`{"session_id":%q,"from_seq":2,"includeOutputs":true,"includeContext":true}`, br)
			} else {
				args = fmt.Sprintf(`{"session_id":%q,"cursor":%q}`, br, cur)
			}
			got, err := cat.Execute(ctx, toolrt.Invocation{
				Name: "ReadSession",
				Scope: toolrt.Scope{
					Owner:     own,
					Branch:    "b-caller",
					World:     nil, // No execution world: > 30,000 B would spill to 2 KB preview!
					Selection: tool.Selection{Mode: "agent", Groups: []string{toolsdomain.GroupSessions}},
				},
				Args: args,
			})
			if err != nil {
				t.Fatalf("page %d Catalog.Execute err: %v", pages, err)
			}
			if got.IsError || got.Result == nil || len(got.Result.Parts) != 1 {
				t.Fatalf("page %d unexpected outcome: %+v", pages, got)
			}
			text := got.Result.Parts[0].Text
			if len(text) > toolsdomain.ResultLimit {
				t.Fatalf("page %d len=%d > ResultLimit (%d)", pages, len(text), toolsdomain.ResultLimit)
			}
			if strings.Contains(text, "[Partial preview only") || strings.Contains(text, "Output exceeds the inline limit") {
				t.Fatalf("page %d spilled to preview:\n%s", pages, text[:min(len(text), 400)])
			}
			var parsed struct {
				Page struct {
					NextCursor *string `json:"nextCursor"`
					HasMore    bool    `json:"hasMore"`
				} `json:"page"`
			}
			if err := json.Unmarshal([]byte(text), &parsed); err != nil {
				t.Fatalf("page %d invalid JSON: %v", pages, err)
			}
			if !parsed.Page.HasMore {
				break
			}
			if parsed.Page.NextCursor == nil || *parsed.Page.NextCursor == "" {
				t.Fatalf("page %d hasMore=true but empty nextCursor", pages)
			}
			cur = *parsed.Page.NextCursor
		}
		if pages < 4 {
			t.Fatalf("expected >= 4 pages for 40KB instructions + 42KB CJK, got %d", pages)
		}
	})
}

// SessionReads.List and Read (via real Catalog.Execute for ListSessions and
// ReadSession in both turn & sequence-range modes) redact pre-truncated secret
// prefixes across root auto-titles (15 runes + "..."), forked branch line
// titles (15 runes + "..."), and 200-rune previews.
func TestReadSessionAndListRedactTruncatedPreviewAndTitle(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		ctx := t.Context()
		own := p1.Owner
		reads := sessionReads(d)

		// 1. Secret at position 0 (root auto-title truncates at 15 runes + "...")
		// AND forked branch whose 3rd user turn starts with another secret (line
		// title truncates at 15 runes + "..."), plus a 200-rune preview boundary secret.
		rootKey := "sk-" + "RootPrefix99" + "ZyXwVuTsRqPoNmLkJiHgFeDc"
		forkKey := "sk-" + "ForkPrefix88" + "AbCdEfGhIjKlMnOpQrStUvWx"
		prevKey := "sk-" + "PrevPrefix77" + "LmNoPqRsTuVwXyZ012345678"

		brRoot := kernel.BranchID("b-redact-root-title")
		seedRawEntries(t, d, own, brRoot, []wire.Entry{
			wire.Node{ID: "rt1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: rootKey + " check my root"}}},
			wire.Node{ID: "ra1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "ok"}}},
		})
		brFork := kernel.BranchID("b-redact-fork-title")
		forkRawEntries(t, d, own, brRoot, "ra1", brFork, []wire.Entry{
			wire.Node{ID: "fu1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: forkKey + " fork turn 1"}}},
			wire.Node{ID: "fa1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "a1"}}},
			wire.Node{ID: "fu2", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "turn 2"}}},
			wire.Node{ID: "fa2", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "a2"}}},
			wire.Node{ID: "fu3", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: strings.Repeat("a", 188) + " " + prevKey}}},
		})

		cat, err := toolsapp.RegisterTools(ctx, toolsapp.Deps{}, []toolrt.Tool{
			delegatetool.ListSessions{Reads: reads},
			delegatetool.ReadSession{Reads: reads},
		})
		if err != nil {
			t.Fatalf("RegisterTools: %v", err)
		}
		execTool := func(name, args string) string {
			t.Helper()
			got, err := cat.Execute(ctx, toolrt.Invocation{
				Name: name,
				Scope: toolrt.Scope{
					Owner:     own,
					Branch:    "b-caller",
					Selection: tool.Selection{Mode: "agent", Groups: []string{toolsdomain.GroupSessions}},
				},
				Args: args,
			})
			if err != nil || got.IsError || got.Result == nil || len(got.Result.Parts) != 1 {
				t.Fatalf("Catalog.Execute(%s, %s) = (%+v, %v)", name, args, got, err)
			}
			return got.Result.Parts[0].Text
		}

		leaks := []string{"RootPrefix99", "ForkPrefix88", "PrevPrefix77"}
		payloads := map[string]string{
			"ListSessions":     execTool("ListSessions", `{"mode":"recent","limit":10}`),
			"ReadRootTurn":     execTool("ReadSession", fmt.Sprintf(`{"session_id":%q}`, brRoot)),
			"ReadRootSeqRange": execTool("ReadSession", fmt.Sprintf(`{"session_id":%q,"from_seq":2}`, brRoot)),
			"ReadForkTurn":     execTool("ReadSession", fmt.Sprintf(`{"session_id":%q}`, brFork)),
			"ReadForkSeqRange": execTool("ReadSession", fmt.Sprintf(`{"session_id":%q,"from_seq":2}`, brFork)),
		}
		for label, body := range payloads {
			for _, leak := range leaks {
				if strings.Contains(body, leak) {
					t.Fatalf("%s leaked truncated secret prefix %q:\n%s", label, leak, body)
				}
			}
			if !strings.Contains(body, "[REDACTED_SECRET]") {
				t.Fatalf("%s missing [REDACTED_SECRET]:\n%s", label, body)
			}
		}
	})
}

// Verifies cross-window AskUserQuestion Q&A pairing (always returning redacted
// output + backward-resolved redacted question even with includeOutputs=false),
// AND verifies 40KB session_message + dense HTML-escaped (<>&) payloads stay
// strictly <= ResultLimit (30,000 B) via real Catalog.Execute (World == nil)
// with zero panics across fitStringField boundaries.
func TestReadSessionAskQuestionPairingAndDenseHTMLSessionMessage(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		ctx := t.Context()
		own := p1.Owner
		reads := sessionReads(d)
		secret := "sk-" + "Ab3dEf6hIj9k" + "LmNoPqRsTuVwXyZ0123456"

		// 1. Cross-window AskUserQuestion: user at seq 2, call at seq 3, answer at seq 4.
		brAsk := kernel.BranchID("b-ask-cross-window")
		seedRawEntries(t, d, own, brAsk, []wire.Entry{
			wire.Node{ID: "a0", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "deploy it"}}},
			wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{
				wire.ToolCall{CallID: "ask-1", Name: "AskUserQuestion", Args: `{"question":"Choose region for ` + secret + `?"}`},
			}},
			wire.Node{ID: "a3", Role: wire.RoleTool, Parts: wire.Parts{
				wire.ToolResult{CallID: "ask-1", Name: "AskUserQuestion", Content: "us-west-2 with " + secret, Status: "ok"},
			}},
		})
		from4 := int64(4)
		askRes, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:        brAsk,
			FromSeq:        &from4,
			IncludeOutputs: false,
		})
		if err != nil {
			t.Fatalf("read cross-window AskUserQuestion: %v", err)
		}
		rawAsk, _ := json.Marshal(askRes)
		if strings.Contains(string(rawAsk), secret) {
			t.Fatalf("AskUserQuestion leaked secret:\n%s", rawAsk)
		}
		items := askRes["items"].([]map[string]any)
		if len(items) != 1 || items[0]["name"] != "AskUserQuestion" {
			t.Fatalf("unexpected AskUserQuestion items: %+v", items)
		}
		if outStr, _ := items[0]["output"].(string); !strings.Contains(outStr, "us-west-2") || !strings.Contains(outStr, "[REDACTED_SECRET]") {
			t.Fatalf("AskUserQuestion missing redacted output when includeOutputs=false: %+v", items[0])
		}
		if qStr, _ := items[0]["question"].(string); !strings.Contains(qStr, "Choose region") || !strings.Contains(qStr, "[REDACTED_SECRET]") {
			t.Fatalf("AskUserQuestion missing cross-window redacted question: %+v", items[0])
		}

		// 2. 40KB session_message + dense <>& characters (6x JSON expansion) through
		// real Catalog.Execute with World == nil must stay <= 30,000 B and never panic.
		brHTML := kernel.BranchID("b-dense-html-msg")
		denseMsg := "START_HTML_" + strings.Repeat("<>&", 5000) + "_END_HTML"
		displayBytes, err := json.Marshal(map[string]any{
			"session_message": map[string]any{
				"from_session_id": "b-peer",
				"message":         denseMsg,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		seedRawEntries(t, d, own, brHTML, []wire.Entry{
			wire.Node{
				ID:      "sm1",
				Role:    wire.RoleUser,
				Display: displayBytes,
				Parts:   wire.Parts{wire.Text{Text: denseMsg}},
			},
			wire.Node{
				ID:    "u-edge",
				Role:  wire.RoleUser,
				Parts: wire.Parts{wire.Text{Text: strings.Repeat("<>&", 4500)}},
			},
		})
		cat, err := toolsapp.RegisterTools(ctx, toolsapp.Deps{}, []toolrt.Tool{delegatetool.ReadSession{Reads: reads}})
		if err != nil {
			t.Fatalf("RegisterTools: %v", err)
		}
		cur := ""
		pages := 0
		for {
			pages++
			if pages > 16 {
				t.Fatalf("dense HTML pagination did not terminate after %d pages", pages)
			}
			var args string
			if cur == "" {
				args = fmt.Sprintf(`{"session_id":%q,"from_seq":2,"includeOutputs":true,"maxOutputCharsPerItem":20000}`, brHTML)
			} else {
				args = fmt.Sprintf(`{"session_id":%q,"cursor":%q}`, brHTML, cur)
			}
			got, err := cat.Execute(ctx, toolrt.Invocation{
				Name: "ReadSession",
				Scope: toolrt.Scope{
					Owner:     own,
					Branch:    "b-caller",
					World:     nil,
					Selection: tool.Selection{Mode: "agent", Groups: []string{toolsdomain.GroupSessions}},
				},
				Args: args,
			})
			if err != nil {
				t.Fatalf("dense HTML page %d err: %v", pages, err)
			}
			if got.IsError || got.Result == nil || len(got.Result.Parts) != 1 {
				t.Fatalf("dense HTML page %d outcome: %+v", pages, got)
			}
			text := got.Result.Parts[0].Text
			if len(text) > toolsdomain.ResultLimit {
				t.Fatalf("dense HTML page %d len=%d > ResultLimit", pages, len(text))
			}
			var parsed struct {
				Page struct {
					NextCursor *string `json:"nextCursor"`
					HasMore    bool    `json:"hasMore"`
				} `json:"page"`
			}
			if err := json.Unmarshal([]byte(text), &parsed); err != nil {
				t.Fatalf("dense HTML page %d invalid JSON: %v", pages, err)
			}
			if !parsed.Page.HasMore {
				break
			}
			cur = *parsed.Page.NextCursor
		}
		if pages < 5 {
			t.Fatalf("expected >= 5 pages for 40KB+ dense <>& items, got %d", pages)
		}
	})
}

// Verifies sequence-range cursor hardening:
//   - Frozen maxOutputCharsPerItem is preserved across cursor resume, and a
//     conflicting explicit maxOutputCharsPerItem is rejected with ErrBadCursor.
//   - Tampered frozen_head > head, wrong char_target for phase, out-of-range
//     item_index, and out-of-range byte_offset are all rejected with ErrBadCursor.
func TestReadSessionRangeCursorHardening(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		ctx := t.Context()
		own := p1.Owner
		br := kernel.BranchID("b-cursor-harden")
		seedRawEntries(t, d, own, br, []wire.Entry{
			wire.Node{ID: "h1", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: strings.Repeat("x", 35_000)}}},
			wire.Node{ID: "h2a", Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolCall{CallID: "c1", Name: "bash", Args: `{"cmd":"echo hi"}`}}},
			wire.Node{ID: "h2", Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "c1", Name: "bash", Content: strings.Repeat("y", 100), Status: "ok"}}},
		})
		reads := sessionReads(d)
		from2 := int64(2)
		maxCh := 15
		p1Res, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:               br,
			FromSeq:               &from2,
			IncludeOutputs:        true,
			MaxOutputCharsPerItem: &maxCh,
		})
		if err != nil {
			t.Fatalf("page 1: %v", err)
		}
		curStr := *p1Res["page"].(map[string]any)["nextCursor"].(*string)

		// Conflicting maxOutputCharsPerItem on resume -> ErrBadCursor.
		wrongMax := 50
		if _, err := reads.Read(ctx, own, runapp.ReadSessionOptions{
			Session:               br,
			Cursor:                curStr,
			MaxOutputCharsPerItem: &wrongMax,
		}); !errors.Is(err, convapp.ErrBadCursor) {
			t.Fatalf("conflicting maxOutputCharsPerItem err = %v, want ErrBadCursor", err)
		}

		// Omitting maxOutputCharsPerItem uses frozen maxCh=15 on seq 3 tool_result!
		p2Res, err := reads.Read(ctx, own, runapp.ReadSessionOptions{Session: br, Cursor: curStr})
		if err != nil {
			t.Fatalf("page 2: %v", err)
		}
		foundTool := false
		for _, m := range p2Res["items"].([]map[string]any) {
			if m["type"] == "tool_result" {
				foundTool = true
				if out, _ := m["output"].(string); len(out) != 15 {
					t.Fatalf("resumed tool_result output len = %d, want frozen maxChars=15", len(out))
				}
			}
		}
		if !foundTool {
			t.Fatalf("page 2 missing seq 3 tool_result: %+v", p2Res["items"])
		}

		// Tampered cursor payloads all return ErrBadCursor.
		rawBytes, err := base64.RawURLEncoding.DecodeString(curStr)
		if err != nil {
			t.Fatal(err)
		}
		tamper := func(name string, mutate func(r map[string]any)) {
			t.Helper()
			var obj map[string]any
			if err := json.Unmarshal(rawBytes, &obj); err != nil {
				t.Fatal(err)
			}
			mutate(obj["range"].(map[string]any))
			b, _ := json.Marshal(obj)
			tok := base64.RawURLEncoding.EncodeToString(b)
			if _, err := reads.Read(ctx, own, runapp.ReadSessionOptions{Session: br, Cursor: tok}); !errors.Is(err, convapp.ErrBadCursor) {
				t.Fatalf("tampered cursor %s err = %v, want ErrBadCursor", name, err)
			}
		}
		tamper("frozen_head > head", func(r map[string]any) { r["frozen_head"] = 999 })
		tamper("items phase with leading_context target", func(r map[string]any) { r["char_target"] = "leading_context" })
		tamper("context phase without include_context", func(r map[string]any) {
			r["phase"] = "context"
			r["include_context"] = false
			r["seq"] = 0
			r["item_index"] = 0
			r["byte_offset"] = 0
			r["char_target"] = ""
		})
		tamper("item_index out of range", func(r map[string]any) { r["item_index"] = 9; r["byte_offset"] = 0; r["char_target"] = "" })
		tamper("byte_offset out of range", func(r map[string]any) { r["byte_offset"] = 999_999 })
	})
}
