package httpapi

import (
	"time"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// The JSON shapes are this package's published language, decoupled from
// the domain field names.

type specJSON struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Instructions  string   `json:"instructions"`
	Model         string   `json:"model"`
	ModelKey      string   `json:"model_key,omitempty"`
	ImageModel    string   `json:"image_model,omitempty"`
	ImageModelKey string   `json:"image_model_key,omitempty"`
	Thinking      string   `json:"thinking"`
	Mode          string   `json:"mode"`
	ToolGroups    []string `json:"tool_groups"`
	Skills        []string `json:"skills"`
}

func specOut(s domain.Spec, entries []modelapp.ModelEntry, clientGroups []string) specJSON {
	out := specJSON{Name: s.Name, Description: s.Description, Instructions: s.Instructions,
		Model: string(s.Model), ImageModel: string(s.ImageModel), Thinking: string(s.Thinking), Mode: string(s.Mode),
		ToolGroups: toolsdomain.SwitchableGroups(s.ToolGroups, clientGroups), Skills: []string{}}
	if s.Model != "" {
		if e := findModel(entries, string(s.Model)); e != nil {
			out.ModelKey = e.Key
		}
	}
	if s.ImageModel != "" {
		if e := findModel(entries, string(s.ImageModel)); e != nil {
			out.ImageModelKey = e.Key
		}
	}
	for _, n := range s.Skills {
		out.Skills = append(out.Skills, string(n))
	}
	return out
}

func (j specJSON) spec(entries []modelapp.ModelEntry) domain.Spec {
	model := domain.CatalogModelID(j.Model)
	if j.Model != "" {
		if e := findModel(entries, j.Model); e != nil {
			model = domain.CatalogModelID(e.ID)
		}
	}
	imageModel := domain.CatalogModelID(j.ImageModel)
	if j.ImageModel != "" {
		if e := findModel(entries, j.ImageModel); e != nil {
			imageModel = domain.CatalogModelID(e.ID)
		}
	}
	s := domain.Spec{Name: j.Name, Description: j.Description, Instructions: j.Instructions,
		Model: model, ImageModel: imageModel, Thinking: kernel.ThinkingLevel(j.Thinking),
		Mode: domain.Mode(j.Mode), ToolGroups: j.ToolGroups}
	for _, n := range j.Skills {
		s.Skills = append(s.Skills, domain.SkillName(n))
	}
	return s
}

func findModel(entries []modelapp.ModelEntry, ref string) *modelapp.ModelEntry {
	for i := range entries {
		if string(entries[i].ID) == ref {
			return &entries[i]
		}
	}
	for i := range entries {
		if entries[i].Key == ref {
			return &entries[i]
		}
	}
	return nil
}

type refJSON struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

func refOut(r domain.PresetRef) refJSON {
	return refJSON{Kind: string(r.Kind), ID: string(r.ID), Version: r.Version}
}

func timeOut(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// agentJSON is one entry of the agent list.
type agentJSON struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Version   int64    `json:"version"`
	ReadOnly  bool     `json:"read_only"`
	Spec      specJSON `json:"spec"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

func agentOut(v domain.PresetView, entries []modelapp.ModelEntry, clientGroups []string) agentJSON {
	return agentJSON{ID: string(v.Ref.ID), Kind: string(v.Ref.Kind), Version: v.Ref.Version,
		ReadOnly: v.ReadOnly, Spec: specOut(v.Spec, entries, clientGroups),
		CreatedAt: timeOut(v.CreatedAt), UpdatedAt: timeOut(v.UpdatedAt)}
}

type defaultConfigJSON struct {
	Model         string   `json:"model"`
	ModelKey      string   `json:"model_key,omitempty"`
	ImageModel    string   `json:"image_model,omitempty"`
	ImageModelKey string   `json:"image_model_key,omitempty"`
	Thinking      string   `json:"thinking"`
	Instructions  string   `json:"instructions"`
	ToolGroups    []string `json:"tool_groups"`
	Skills        []string `json:"skills"`
}

type agentsListJSON struct {
	Agents        []agentJSON        `json:"agents"`
	DefaultConfig *defaultConfigJSON `json:"default_config,omitempty"`
}

func defaultConfigOut(s domain.Spec, defaultModel string, clientGroups []string, entries []modelapp.ModelEntry) *defaultConfigJSON {
	out := &defaultConfigJSON{
		Model:        defaultModel,
		ImageModel:   string(s.ImageModel),
		Thinking:     string(s.Thinking),
		Instructions: s.Instructions,
		ToolGroups:   toolsdomain.SwitchableGroups(s.ToolGroups, clientGroups),
		Skills:       []string{},
	}
	if s.Model != "" {
		out.Model = string(s.Model)
		if e := findModel(entries, string(s.Model)); e != nil {
			out.ModelKey = e.Key
		}
	} else if defaultModel != "" {
		out.ModelKey = defaultModel
	}
	if s.ImageModel != "" {
		if e := findModel(entries, string(s.ImageModel)); e != nil {
			out.ImageModelKey = e.Key
		}
	}
	for _, k := range s.Skills {
		out.Skills = append(out.Skills, string(k))
	}
	return out
}

type draftJSON struct {
	Tree    string   `json:"tree"`
	Base    refJSON  `json:"base"`
	Version int64    `json:"version"`
	Spec    specJSON `json:"spec"`
}

func draftOut(d domain.Draft, entries []modelapp.ModelEntry, clientGroups []string) draftJSON {
	return draftJSON{Tree: string(d.Tree()), Base: refOut(d.Base()), Version: d.Version(), Spec: specOut(d.Spec(), entries, clientGroups)}
}

type skillJSON struct {
	Name                   string `json:"name"`
	Description            string `json:"description"`
	Source                 string `json:"source"`
	Hash                   string `json:"hash"`
	DisableModelInvocation bool   `json:"disable_model_invocation,omitempty"`
}

type skillDetailJSON struct {
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Instruction   string            `json:"instruction"`
	BasePath      string            `json:"base_path,omitempty"`
	License       string            `json:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	AllowedTools  []string          `json:"allowed_tools,omitempty"`
	Resources     []string          `json:"resources,omitempty"`
}

type skillProblemJSON struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Error  string `json:"error"`
}

type skillsJSON struct {
	Skills   []skillJSON        `json:"skills"`
	Problems []skillProblemJSON `json:"problems"`
}

func skillsOut(skills []domain.Skill, problems []app.SkillProblem) skillsJSON {
	out := skillsJSON{Skills: []skillJSON{}, Problems: []skillProblemJSON{}}
	for _, s := range skills {
		out.Skills = append(out.Skills, skillJSON{
			Name: string(s.Name), Description: s.Description,
			Source: string(s.Source), Hash: string(s.Hash),
			DisableModelInvocation: s.NoModelInvocation,
		})
	}
	for _, p := range problems {
		out.Problems = append(out.Problems, skillProblemJSON{Name: string(p.Name), Source: string(p.Source), Error: p.Err.Error()})
	}
	return out
}

func skillDetailOut(s app.SkillDetail) skillDetailJSON {
	return skillDetailJSON{
		Name: string(s.Name), Description: s.Description, Instruction: s.Instruction,
		BasePath: s.BasePath, License: s.License, Compatibility: s.Compatibility,
		Metadata: s.Metadata, AllowedTools: s.AllowedTools, Resources: s.Resources,
	}
}

// Request bodies.
type (
	createAgentReq struct {
		ID   string   `json:"id"`
		Spec specJSON `json:"spec"`
	}
	updateAgentReq struct {
		Version int64    `json:"version"`
		Spec    specJSON `json:"spec"`
	}
	// editDraftReq: version 0 creates the draft from base.
	editDraftReq struct {
		Base    string   `json:"base"`
		Version int64    `json:"version"`
		Spec    specJSON `json:"spec"`
	}
	promoteReq struct {
		Version int64 `json:"version"`
	}
	saveAsReq struct {
		Version int64  `json:"version"`
		ID      string `json:"id"`
		Name    string `json:"name"`
	}
)
