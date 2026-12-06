package data_test

import (
	"context"
	"strings"
	"testing"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdata "github.com/mochyai/mochy/internal/conversation/data"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdata "github.com/mochyai/mochy/internal/work/data"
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
	allMigs := []store.Migrations{convdata.Migrations(), memorydata.Migrations(), workdata.Migrations()}
	matrix.Run(t, allMigs, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		st := convdata.New(db, wire.NewRegistry())
		convSvc := convapp.NewService(st.Bind, st)

		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			d.Conv = convSvc
			return d
		})
		f.enable(true)

		seedBranch := func(tag string, entries []wire.Entry) (kernel.BranchID, kernel.Seq) {
			t.Helper()
			tree := kernel.TreeID("t-" + tag + "-" + uniq())
			br := kernel.BranchID("b-" + tag + "-" + uniq())
			held, release := db.Process().Hold(ctx, kernel.WriterKey(br))
			defer release()
			var head kernel.Seq
			must(t, "seed "+tag, db.InTx(held, func(ctx context.Context, tx store.Tx) error {
				r := st.Bind(tx, noopFacts{})
				if err := convapp.NewOpenRoot().Do(ctx, r, f.owner, tree, br, f.clock.Now()); err != nil {
					return err
				}
				lease, err := r.Leases().Acquire(ctx, kernel.WriterKey(br))
				if err != nil {
					return err
				}
				_, h, err := convapp.NewAppendEntries().Do(ctx, r, br, 1, &lease, entries)
				head = h
				return err
			}))
			return br, head
		}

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
				bUser, head := seedBranch(tc.name+"-user", []wire.Entry{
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

				libRun := fenceRun("lib-" + tc.name)
				if !fenceAcquire(f, libRun, domain.ActiveTarget{Branch: bUser, ToSeq: head}, 0) {
					t.Fatal("failed to acquire maintenance slot")
				}
				got, err := f.svc.ReadAuthorizedSlice(ctx, f.owner, libRun, bUser, 2, head)
				must(t, "ReadAuthorizedSlice", err)
				f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
					_, err := r.V2.ReleaseActiveRun(f.owner, domain.DefaultScopeID, libRun, f.clock.Now())
					return err
				})

				if !strings.Contains(got, "user-fact-"+tc.name) || !strings.Contains(got, "assistant-reply-"+tc.name) {
					t.Errorf("slice missing conversation content:\n%s", got)
				}
				if !strings.Contains(got, "<source-system-prompt>") || !strings.Contains(got, "sys-prompt-role") {
					t.Errorf("slice missing source system prompt:\n%s", got)
				}
				if !strings.Contains(got, "<source-leading-context>") || !strings.Contains(got, "EPOCH_DIR_SECRET_"+tc.name) {
					t.Errorf("slice missing hoisted epoch leading context:\n%s", got)
				}
				if strings.Count(got, "EPOCH_DIR_SECRET_"+tc.name) != 1 {
					t.Errorf("hoisted epoch prose duplicated in slice:\n%s", got)
				}
				if !strings.Contains(got, "DELTA_DIR_SECRET_"+tc.name) {
					t.Errorf("slice missing in-range delta context:\n%s", got)
				}
				if strings.Contains(got, "SECRET_MEMORY_FRAGMENT") {
					t.Errorf("MemoryFragments leaked into librarian slice:\n%s", got)
				}
				if !strings.Contains(got, "[harness context]") || !strings.Contains(got, "KEEP_TODO_"+tc.name) {
					t.Errorf("todo reminder missing from librarian slice as [harness context]:\n%s", got)
				}

				// External source branch with context entries stays extractable (not blocked) after PostRun,
				// and its tool output carries name + sources metadata into the librarian slice.
				rExt := kernel.RunID("r-ext-" + uniq())
				bExt, extHead := seedBranch(tc.name+"-ext", []wire.Entry{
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
				fenceForeground(f, bExt)
				out := settlePostRun(f, app.Task{
					Owner:     f.owner,
					ScopeID:   domain.DefaultScopeID,
					Epoch:     f.state().ResetEpoch,
					Branch:    bExt,
					Run:       rExt,
					Succeeded: true,
				})
				if out.Kind != workdomain.OutcomeSucceeded {
					t.Fatalf("PostRun outcome = %+v", out)
				}
				cur, ok := fenceCursor(f, bExt)
				if !ok || cur.Closed || cur.DueAt == nil {
					t.Fatalf("bExt cursor = (%+v, %v), want active with DueAt != nil", cur, ok)
				}
				extRun := fenceRun("lib-ext-" + tc.name)
				if !fenceAcquire(f, extRun, domain.ActiveTarget{Branch: bExt, ToSeq: extHead}, f.state().ResetEpoch) {
					t.Fatal("failed to acquire slot for bExt")
				}
				extSlice, err := f.svc.ReadAuthorizedSlice(ctx, f.owner, extRun, bExt, 2, extHead)
				must(t, "ReadAuthorizedSlice bExt", err)
				f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
					_, err := r.V2.ReleaseActiveRun(f.owner, domain.DefaultScopeID, extRun, f.clock.Now())
					return err
				})
				if !strings.Contains(extSlice, `"name":"WebSearch"`) || !strings.Contains(extSlice, `"sources":["web:1"]`) {
					t.Errorf("bExt slice missing tool name or sources marker:\n%s", extSlice)
				}
			})
		}
	})
}
