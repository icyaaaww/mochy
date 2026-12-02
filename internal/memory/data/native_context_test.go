package data_test

import (
	"context"
	"strings"
	"testing"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdata "github.com/mochyai/mochy/internal/conversation/data"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	memoryworker "github.com/mochyai/mochy/internal/memory/worker"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Across legacy, native, and mixed context-entry histories read from real
// conversation logs, Sources.Records skips native context entries, wake runs
// still classify userTurn and external sources accurately, and stage-1
// extraction excludes all Epoch/Delta text while keeping other injections
// (such as todo reminders) as [harness context].
func TestMemoryPipelineWithNativeAndLegacyContextEntries(t *testing.T) {
	allMigs := []store.Migrations{convdata.Migrations(), memorydata.Migrations(), workdata.Migrations()}
	matrix.Run(t, allMigs, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		st := convdata.New(db, wire.NewRegistry())
		convSvc := convapp.NewService(st.Bind, st)
		src := memorydata.Sources{View: convSvc.View}

		cfg := domain.DefaultConfig()
		cfg.Enabled = true
		cfg.DisableOnExternalContext = true
		f := &fx{
			t:      t,
			db:     db,
			clock:  logicalclock.New(time.Now().UTC().Add(time.Minute)),
			clouds: newClouds(),
			models: &models{},
			reg:    workapp.NewRegistry(),
			cfg:    cfg,
			owner:  kernel.OwnerID("o-" + uniq()),
		}
		f.cloud = f.clouds.of(f.owner)
		terminal := map[workdomain.KindName]workapp.TerminalHook{}
		f.work = workdata.New(db, workdata.Options{Kinds: f.reg.Spec, Terminal: terminal})
		f.queue = workapp.NewQueue(f.work, f.clock)
		f.svc = app.New(cfg, app.Deps{
			DB:      db,
			Bind:    memorydata.Binder(db),
			Work:    f.queue,
			Cloud:   f.clouds,
			Sources: src,
			Models:  f.models,
			Clock:   f.clock,
		})
		for _, k := range memoryworker.Kinds(f.svc) {
			if err := f.reg.Register(k); err != nil {
				t.Fatal(err)
			}
		}
		for k, h := range memoryworker.Terminal(f.svc) {
			terminal[k] = h
		}
		f.enable(true)

		seedBranch := func(tag string, entries []wire.Entry) kernel.BranchID {
			t.Helper()
			tree := kernel.TreeID("t-" + tag + "-" + uniq())
			br := kernel.BranchID("b-" + tag + "-" + uniq())
			held, release := db.Process().Hold(ctx, kernel.WriterKey(br))
			defer release()
			must(t, "seed "+tag, db.InTx(held, func(ctx context.Context, tx store.Tx) error {
				r := st.Bind(tx, noopFacts{})
				if err := convapp.NewOpenRoot().Do(ctx, r, f.owner, tree, br, f.clock.Now()); err != nil {
					return err
				}
				lease, err := r.Leases().Acquire(ctx, kernel.WriterKey(br))
				if err != nil {
					return err
				}
				_, _, err = convapp.NewAppendEntries().Do(ctx, r, br, 1, &lease, entries)
				return err
			}))
			return br
		}

		endRun := func(e app.Ended) {
			t.Helper()
			must(t, "RunEnded", db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				return f.svc.RunEnded(ctx, tx, e)
			}))
		}

		legacyEpoch := func(run kernel.RunID, text string) wire.Entry {
			return wire.Node{
				ID:           kernel.NodeID("le-" + uniq()),
				Role:         wire.RoleInjection,
				Origin:       wire.Origin{Run: run},
				Parts:        wire.Parts{wire.Text{Text: text}},
				ContextEpoch: &wire.ContextEpoch{Instructions: "sys", InstructionsHash: wire.InstructionsHash("sys"), Reason: wire.EpochReasonInitial},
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
					Instructions:     "sys",
					InstructionsHash: wire.InstructionsHash("sys"),
					Reason:           wire.EpochReasonInitial,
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
				beforeExtracts := len(f.models.inputs)

				// 1. Wake run with a real queued user message (userTurn == true)
				// plus Epoch, Delta, and a TodoReminder injection.
				rWakeUser := kernel.RunID("r-wu-" + uniq())
				bUser := seedBranch(tc.name+"-user", []wire.Entry{
					wire.Node{
						ID:       kernel.NodeID("u-" + uniq()),
						Role:     wire.RoleUser,
						ClientID: "inbox_1",
						Origin:   wire.Origin{Run: rWakeUser},
						Parts:    wire.Parts{wire.Text{Text: "user-fact-" + tc.name}},
					},
					tc.epoch(rWakeUser, "<system-reminder>\nEPOCH_DIR_SECRET_"+tc.name+"\n</system-reminder>"),
					wire.Node{
						ID:     kernel.NodeID("rem-" + uniq()),
						Role:   wire.RoleInjection,
						Origin: wire.Origin{Run: rWakeUser},
						Parts:  wire.Parts{wire.Text{Text: "<todo_reminder>\nKEEP_TODO_" + tc.name + "\n</todo_reminder>"}},
					},
					tc.delta(rWakeUser, "<system-reminder>\nDELTA_DIR_SECRET_"+tc.name+"\n</system-reminder>"),
					wire.Node{
						ID:     kernel.NodeID("a-" + uniq()),
						Role:   wire.RoleAssistant,
						Origin: wire.Origin{Run: rWakeUser},
						Parts:  wire.Parts{wire.Text{Text: "assistant-reply-" + tc.name}},
					},
				})
				endRun(app.Ended{Run: rWakeUser, Owner: f.owner, Branch: bUser, Starts: true, Wake: true})
				f.drain()
				if th := f.thread(bUser); th.Mode != app.ModeEnabled {
					t.Fatalf("bUser mode after wake user turn = %q, want %q", th.Mode, app.ModeEnabled)
				}

				// 2. Wake run with only a notice + context entries (userTurn == false):
				// must NOT trigger generation or record a thread row on its own.
				rWakeNotice := kernel.RunID("r-wn-" + uniq())
				bNotice := seedBranch(tc.name+"-notice", []wire.Entry{
					wire.Node{
						ID:       kernel.NodeID("un-" + uniq()),
						Role:     wire.RoleUser,
						ClientID: "inbox_2",
						Display:  []byte(`{"system_reminder":{"type":"subagent"}}`),
						Origin:   wire.Origin{Run: rWakeNotice},
						Parts:    wire.Parts{wire.Text{Text: "background notice"}},
					},
					tc.epoch(rWakeNotice, "EPOCH_NOTICE_"+tc.name),
					wire.Node{
						ID:     kernel.NodeID("an-" + uniq()),
						Role:   wire.RoleAssistant,
						Origin: wire.Origin{Run: rWakeNotice},
						Parts:  wire.Parts{wire.Text{Text: "noted"}},
					},
				})
				endRun(app.Ended{Run: rWakeNotice, Owner: f.owner, Branch: bNotice, Starts: true, Wake: true})
				f.drain()
				if state(f, func(r app.StateRepo) (bool, error) {
					_, ok, err := r.Thread(f.owner, bNotice)
					return ok, err
				}) {
					t.Fatalf("notice-only wake branch unexpectedly recorded as tracked thread")
				}

				// 3. Run with an external source annotation (external == true):
				// must be marked ModePolluted and never extracted.
				rExt := kernel.RunID("r-ext-" + uniq())
				bExt := seedBranch(tc.name+"-ext", []wire.Entry{
					wire.Node{
						ID:          kernel.NodeID("ue-" + uniq()),
						Role:        wire.RoleUser,
						Origin:      wire.Origin{Run: rExt},
						Annotations: wire.Annotations{Sources: []wire.SourceID{"web:1"}},
						Parts:       wire.Parts{wire.Text{Text: "external-content-" + tc.name}},
					},
					tc.epoch(rExt, "EPOCH_EXT_"+tc.name),
					tc.delta(rExt, "DELTA_EXT_"+tc.name),
					wire.Node{
						ID:     kernel.NodeID("ae-" + uniq()),
						Role:   wire.RoleAssistant,
						Origin: wire.Origin{Run: rExt},
						Parts:  wire.Parts{wire.Text{Text: "done"}},
					},
				})
				endRun(app.Ended{Run: rExt, Owner: f.owner, Branch: bExt, Starts: true})
				f.drain()
				if th := f.thread(bExt); th.Mode != app.ModePolluted {
					t.Fatalf("bExt mode = %q, want %q", th.Mode, app.ModePolluted)
				}

				// Advance past idle cutoff and trigger generation via a fresh branch.
				f.advance(7 * time.Hour)
				rTrig := kernel.RunID("r-trig-" + uniq())
				bTrig := seedBranch(tc.name+"-trig", []wire.Entry{
					wire.Node{ID: kernel.NodeID("ut-" + uniq()), Role: wire.RoleUser, Origin: wire.Origin{Run: rTrig}, Parts: wire.Parts{wire.Text{Text: "trigger"}}},
					wire.Node{ID: kernel.NodeID("at-" + uniq()), Role: wire.RoleAssistant, Origin: wire.Origin{Run: rTrig}, Parts: wire.Parts{wire.Text{Text: "ok"}}},
				})
				endRun(app.Ended{Run: rTrig, Owner: f.owner, Branch: bTrig, Starts: true})
				f.drain()

				gotInputs := f.models.inputs[beforeExtracts:]
				var matched string
				for _, in := range gotInputs {
					joined := strings.Join(in, "\n")
					if strings.Contains(joined, "user-fact-"+tc.name) {
						matched = joined
					}
					if strings.Contains(joined, "external-content-"+tc.name) {
						t.Errorf("external-source branch was extracted: %s", joined)
					}
				}
				if matched == "" {
					t.Fatalf("bUser was not extracted; got %d extraction(s)", len(gotInputs))
				}
				if strings.Contains(matched, "EPOCH_DIR_SECRET_"+tc.name) || strings.Contains(matched, "DELTA_DIR_SECRET_"+tc.name) {
					t.Errorf("epoch/delta prose leaked into extraction evidence:\n%s", matched)
				}
				if !strings.Contains(matched, "[harness context]") || !strings.Contains(matched, "KEEP_TODO_"+tc.name) {
					t.Errorf("todo reminder missing from extraction evidence as [harness context]:\n%s", matched)
				}
			})
		}
	})
}
