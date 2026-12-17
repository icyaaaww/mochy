package loop_test

import (
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// TestModelInstructionsEmittedAsDeveloperAfterSystem verifies that per-model
// supplemental instructions are emitted as a RoleDeveloper message immediately
// after the system prompt, without being mixed into persisted ContextEpoch
// instructions, and are omitted on pure-image runs.
func TestModelInstructionsEmittedAsDeveloperAfterSystem(t *testing.T) {
	t.Parallel()

	t.Run("text_run", func(t *testing.T) {
		harnesses(t, func(t *testing.T, newHarness harnessFactory) {
			h := newHarness(t, turn{text: "done", stop: "stop"})
			h.system = "AGENT_SYSTEM"
			h.spec = func(s *app.AttemptSpec) {
				s.Config.ModelInstructions = "MODEL_SUPPLEMENT"
			}
			h.mem.Seed(msg.Node{
				ID:   "u1",
				Meta: msg.NodeMeta{Kind: wire.RoleUser, Origin: wire.Origin{Run: "r1"}},
				Msg:  schema.UserMessage("hello"),
			})

			res := h.mustDrive(app.Ended)
			if res.Outcome.Kind != domain.OutcomeDone {
				t.Fatalf("outcome = %+v, want done", res.Outcome)
			}
			if h.model.calls() != 1 {
				t.Fatalf("model calls = %d, want 1", h.model.calls())
			}
			req := h.model.input(0)
			if len(req) < 2 {
				t.Fatalf("request too short: %v", short(req))
			}
			if req[0].Role != schema.System || req[0].Content != "AGENT_SYSTEM" {
				t.Fatalf("req[0] = (%q, %q), want (system, AGENT_SYSTEM)", req[0].Role, req[0].Content)
			}
			if req[1].Role != msg.RoleDeveloper || req[1].Content != "MODEL_SUPPLEMENT" {
				t.Fatalf("req[1] = (%q, %q), want (developer, MODEL_SUPPLEMENT)", req[1].Role, req[1].Content)
			}

			// Verify ContextEpoch persisted instructions do NOT contain MODEL_SUPPLEMENT.
			hist, err := h.mem.d.Stores.Conversation.ReadMessages(t.Context(), "b1")
			if err != nil {
				t.Fatal(err)
			}
			for _, pe := range hist.View.Entries {
				if ep, ok := wire.ContextEpochOf(pe.Entry); ok {
					if strings.Contains(ep.Instructions, "MODEL_SUPPLEMENT") {
						t.Fatalf("ModelInstructions leaked into persisted ContextEpoch: %q", ep.Instructions)
					}
				}
			}
		})
	})

	t.Run("pure_image_run_omits_model_instructions", func(t *testing.T) {
		harnesses(t, func(t *testing.T, newHarness harnessFactory) {
			h := newHarness(t, turn{text: "image ok", stop: "stop"})
			h.system = "AGENT_SYSTEM"
			h.spec = func(s *app.AttemptSpec) {
				s.Config.ModelInstructions = "MODEL_SUPPLEMENT"
				s.Config.Caps = modeldomain.Capabilities{
					Modalities: modeldomain.Modalities{
						In:  []modeldomain.Modality{modeldomain.ModalityText},
						Out: []modeldomain.Modality{modeldomain.ModalityImage},
					},
				}
			}
			h.mem.Seed(msg.Node{
				ID:   "u1",
				Meta: msg.NodeMeta{Kind: wire.RoleUser, Origin: wire.Origin{Run: "r1"}},
				Msg:  schema.UserMessage("draw a cat"),
			})

			res := h.mustDrive(app.Ended)
			if res.Outcome.Kind != domain.OutcomeDone {
				t.Fatalf("outcome = %+v, want done", res.Outcome)
			}
			if h.model.calls() != 1 {
				t.Fatalf("model calls = %d, want 1", h.model.calls())
			}
			for i, item := range h.model.input(0) {
				if item.Role == schema.System || item.Role == msg.RoleDeveloper || strings.Contains(item.Content, "MODEL_SUPPLEMENT") {
					t.Fatalf("pure-image req[%d] unexpectedly emitted system/developer message: role=%q content=%q", i, item.Role, item.Content)
				}
			}
		})
	})
}
