// Package llm is memory's model calls as internal runs on the owner's
// model route: stage 1 as one direct call with a strict reply schema,
// consolidation as an agent with only the workspace's file tools.
package llm

import (
	"context"
	"crypto/rand"
	"encoding/json"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/memory/tool"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
)

// The internal runs' names and usage purposes, upstream's.
const (
	PurposeStage1        = "memory_stage1"
	PurposeConsolidation = "memory_consolidation"
)

// Models is app.Models on the router and the catalog.
type Models struct {
	Router  *modelapp.Router
	Catalog *modelapp.Catalog
}

var _ app.Models = Models{}

// model is the catalog id a configured or run model names, by id, key or
// name; empty, or one the catalog does not list, goes to routing as given.
func (m Models) model(ctx context.Context, o kernel.OwnerID, name string) modeldomain.ModelID {
	if name == "" {
		return ""
	}
	entries, err := m.Catalog.List(ctx, o)
	if err != nil {
		return modeldomain.ModelID(name)
	}
	if e := modelapp.FindModel(entries, name); e != nil {
		return e.ID
	}
	return modeldomain.ModelID(name)
}

// ContextWindow is the catalog window of the model the call names.
func (m Models) ContextWindow(ctx context.Context, o kernel.OwnerID, name string) int {
	id := m.model(ctx, o, name)
	if id == "" {
		return 0
	}
	c, err := m.Catalog.Capabilities(ctx, o, id)
	if err != nil {
		return 0
	}
	return c.ContextWindow
}

func (m Models) spec(ctx context.Context, c app.Call, purpose string) modelapp.CallSpec {
	run := kernel.RunID("memory_" + rand.Text())
	return modelapp.CallSpec{Owner: c.Owner, Lease: c.Lease, Purpose: purpose, Model: m.model(ctx, c.Owner, c.Model),
		Run: run, Root: run}
}

// Extract is one direct call: the instruction as the system prompt, the
// inputs as user messages, the reply held to the stage-1 schema, low
// reasoning.
func (m Models) Extract(ctx context.Context, c app.Call, instruction string, inputs []string) (string, error) {
	msgs := make([]*schema.Message, 0, len(inputs))
	for _, in := range inputs {
		msgs = append(msgs, schema.UserMessage(in))
	}
	spec := m.spec(ctx, c, PurposeStage1)
	spec.Effort = "low"
	spec.Output = &modelapp.OutputSchema{Name: domain.OutputSchemaName, Schema: json.RawMessage(domain.StageOneOutputSchema)}
	got, err := m.Router.RunInternal(ctx, msgs, modelapp.InternalRun{Spec: spec, Name: PurposeStage1, Instruction: instruction, Direct: true})
	if err != nil {
		return "", err
	}
	return got[len(got)-1].Content, nil
}

// Consolidate runs the consolidation agent at medium reasoning with only
// the workspace's file tools: no shell, network or other user directory.
func (m Models) Consolidate(ctx context.Context, c app.Call, w *domain.Workspace, prompt string) error {
	spec := m.spec(ctx, c, PurposeConsolidation)
	spec.Effort = "medium"
	_, err := m.Router.RunInternal(ctx, []*schema.Message{schema.UserMessage(prompt)},
		modelapp.InternalRun{Spec: spec, Name: PurposeConsolidation, Tools: tool.AgentTools(w)})
	return err
}
