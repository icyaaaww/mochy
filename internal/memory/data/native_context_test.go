package data_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

type noopFacts struct{}

func (noopFacts) Publish(context.Context, ...wire.Fact) error { return nil }

// Across legacy, native, and mixed context-entry histories read from real
// conversation logs, Memory v2 passes source system prompt, leading context
// prose, in-range deltas, todo reminders, and tool external source markers to
// the librarian while strictly excluding ContextEpoch.MemoryFragments, and
// PostRun keeps external-source branches schedulable.
func TestMemoryV2WithNativeAndLegacyContextEntries(t *testing.T) {
	t.Parallel()
	matrix.Run(t, libAllMigs, func(t *testing.T, db store.DB) {
		l := newLibFx(t, db)

		legacyEpoch := func(run kernel.RunID, text string) wire.Entry {
			return wire.Node{
				ID:           kernel.NodeID("le-" + uniq()),
				Role:         wire.RoleInjection,
				Origin:       wire.Origin{Run: run},
				Parts:        wire.Parts{wire.Text{Text: text}},
				ContextEpoch: &wire.ContextEpoch{Instructions: "sys-prompt-role", InstructionsHash: wire.InstructionsHash("sys-prompt-role"), Reason: wire.EpochReasonInitial, MemoryFragments: []string{"SECRET_MEMORY_FRAGMENT"}},
			}
		}
		legacyDelta := func(run kernel.RunID, text string) wire.Entry {
			return wire.Node{
				ID:           kernel.NodeID("ld-" + uniq()),
				Role:         wire.RoleInjection,
				Origin:       wire.Origin{Run: run},
				Parts:        wire.Parts{wire.Text{Text: text}},
				ContextDelta: &wire.ContextDelta{WebMonth: "December 2026"},
			}
		}
		nativeEpoch := func(text string) wire.Entry {
			return wire.ContextEpochEntry{
				Text: text,
				ContextEpoch: wire.ContextEpoch{
					Instructions:     "sys-prompt-role",
					InstructionsHash: wire.InstructionsHash("sys-prompt-role"),
					Reason:           wire.EpochReasonInitial,
					MemoryFragments:  []string{"SECRET_MEMORY_FRAGMENT"},
				},
			}
		}
		nativeDelta := func(text string) wire.Entry {
			return wire.ContextDeltaEntry{
				Text:         text,
				ContextDelta: wire.ContextDelta{WebMonth: "December 2026"},
			}
		}

		for _, tc := range []struct {
			name  string
			epoch func(kernel.RunID, string) wire.Entry
			delta func(kernel.RunID, string) wire.Entry
		}{
			{"legacy", legacyEpoch, legacyDelta},
			{"native", func(_ kernel.RunID, s string) wire.Entry { return nativeEpoch(s) }, func(_ kernel.RunID, s string) wire.Entry { return nativeDelta(s) }},
			{"mixed", legacyEpoch, func(_ kernel.RunID, s string) wire.Entry { return nativeDelta(s) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rUser := kernel.RunID("r-u-" + uniq())
				bUser, _ := l.seedBranch(tc.name+"-user", []wire.Entry{
					wire.Node{
						ID:       kernel.NodeID("u-" + uniq()),
						Role:     wire.RoleUser,
						ClientID: "inbox_1",
						Origin:   wire.Origin{Run: rUser},
						Parts:    wire.Parts{wire.Text{Text: "user-fact-" + tc.name}},
					},
					tc.epoch(rUser, "<system-reminder>\nEPOCH_DIR_SECRET_"+tc.name+"\n</system-reminder>"),
					wire.Node{
						ID:     kernel.NodeID("rem-" + uniq()),
						Role:   wire.RoleInjection,
						Origin: wire.Origin{Run: rUser},
						Parts:  wire.Parts{wire.Text{Text: "<todo_reminder>\nKEEP_TODO_" + tc.name + "\n</todo_reminder>"}},
					},
					tc.delta(rUser, "<system-reminder>\nDELTA_DIR_SECRET_"+tc.name+"\n</system-reminder>"),
					wire.Node{
						ID:     kernel.NodeID("a-" + uniq()),
						Role:   wire.RoleAssistant,
						Origin: wire.Origin{Run: rUser},
						Parts:  wire.Parts{wire.Text{Text: "assistant-reply-" + tc.name}},
					},
				})

				req, ok := l.scheduleAndMaintain(bUser)
				if !ok {
					t.Fatalf("failed to dispatch librarian for %s", tc.name)
				}
				got := req.prompt
				l.releaseSlot(req.run.ID)
				l.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
					_, err := r.V2.MarkCursorClosed(l.owner, domain.DefaultScopeID, bUser)
					return err
				})

				if !strings.Contains(got, "user-fact-"+tc.name) || !strings.Contains(got, "assistant-reply-"+tc.name) {
					t.Errorf("prompt missing conversation content:\n%s", got)
				}
				if !strings.Contains(got, "<source-system-prompt>") || !strings.Contains(got, "sys-prompt-role") {
					t.Errorf("prompt missing source system prompt:\n%s", got)
				}
				if !strings.Contains(got, "<source-leading-context>") || !strings.Contains(got, "EPOCH_DIR_SECRET_"+tc.name) {
					t.Errorf("prompt missing hoisted epoch leading context:\n%s", got)
				}
				if strings.Count(got, "EPOCH_DIR_SECRET_"+tc.name) != 1 {
					t.Errorf("hoisted epoch prose duplicated in prompt:\n%s", got)
				}
				if !strings.Contains(got, "DELTA_DIR_SECRET_"+tc.name) {
					t.Errorf("prompt missing in-range delta context:\n%s", got)
				}
				if strings.Contains(got, "SECRET_MEMORY_FRAGMENT") {
					t.Errorf("MemoryFragments leaked into librarian prompt:\n%s", got)
				}
				if !strings.Contains(got, "[harness context]") || !strings.Contains(got, "KEEP_TODO_"+tc.name) {
					t.Errorf("todo reminder missing from librarian prompt as [harness context]:\n%s", got)
				}

				// External source branch with context entries stays extractable (not blocked) after PostRun,
				// and its folded tool line carries tool name + sources metadata into the librarian prompt.
				rExt := kernel.RunID("r-ext-" + uniq())
				bExt, _ := l.seedBranch(tc.name+"-ext", []wire.Entry{
					wire.Node{
						ID:     kernel.NodeID("ue-" + uniq()),
						Role:   wire.RoleUser,
						Origin: wire.Origin{Run: rExt},
						Parts:  wire.Parts{wire.Text{Text: "search docs " + tc.name}},
					},
					tc.epoch(rExt, "EPOCH_EXT_"+tc.name),
					wire.Node{
						ID:     kernel.NodeID("ac-" + uniq()),
						Role:   wire.RoleAssistant,
						Origin: wire.Origin{Run: rExt},
						Parts:  wire.Parts{wire.ToolCall{CallID: "c-web", Name: "WebSearch", Args: `{"query":"docs"}`}},
					},
					wire.Node{
						ID:          kernel.NodeID("te-" + uniq()),
						Role:        wire.RoleTool,
						Origin:      wire.Origin{Run: rExt},
						Annotations: wire.Annotations{Sources: []wire.SourceID{"web:1"}},
						Parts:       wire.Parts{wire.ToolResult{CallID: "c-web", Name: "WebSearch", Content: "external-content-" + tc.name}},
					},
					tc.delta(rExt, "DELTA_EXT_"+tc.name),
					wire.Node{
						ID:     kernel.NodeID("ae-" + uniq()),
						Role:   wire.RoleAssistant,
						Origin: wire.Origin{Run: rExt},
						Parts:  wire.Parts{wire.Text{Text: "done"}},
					},
				})
				fenceForeground(l.fx, bExt)
				out := settlePostRun(l.fx, app.Task{
					Owner:     l.owner,
					ScopeID:   domain.DefaultScopeID,
					Epoch:     l.state().ResetEpoch,
					Branch:    bExt,
					Run:       rExt,
					Succeeded: true,
				})
				if out.Kind != workdomain.OutcomeSucceeded {
					t.Fatalf("PostRun outcome = %+v", out)
				}
				cur, ok := fenceCursor(l.fx, bExt)
				if !ok || cur.Closed || cur.DueAt == nil {
					t.Fatalf("bExt cursor = (%+v, %v), want active with DueAt != nil", cur, ok)
				}
				extReq, ok := l.scheduleAndMaintain(bExt)
				if !ok {
					t.Fatalf("failed to dispatch librarian for bExt %s", tc.name)
				}
				l.releaseSlot(extReq.run.ID)
				l.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
					_, err := r.V2.MarkCursorClosed(l.owner, domain.DefaultScopeID, bExt)
					return err
				})
				if !strings.Contains(extReq.prompt, "WebSearch") || !strings.Contains(extReq.prompt, "sources=web:1") {
					t.Errorf("bExt prompt missing tool name or sources marker:\n%s", extReq.prompt)
				}
			})
		}
	})
}
