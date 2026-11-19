package httpapi

import (
	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// The JSON shapes are this package's published language, decoupled from
// the domain field names.

type specJSON struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Instructions string   `json:"instructions"`
	Model        string   `json:"model"`
	Thinking     string   `json:"thinking"`
	Mode         string   `json:"mode"`
	ToolGroups   []string `json:"tool_groups"`
	Skills       []string `json:"skills"`
}

func specOut(s domain.Spec) specJSON {
	out := specJSON{Name: s.Name, Description: s.Description, Instructions: s.Instructions,
		Model: string(s.Model), Thinking: string(s.Thinking), Mode: string(s.Mode),
		ToolGroups: append([]string{}, s.ToolGroups...), Skills: []string{}}
	for _, n := range s.Skills {
		out.Skills = append(out.Skills, string(n))
	}
	return out
}

func (j specJSON) spec() domain.Spec {
	s := domain.Spec{Name: j.Name, Description: j.Description, Instructions: j.Instructions,
		Model: domain.CatalogModelID(j.Model), Thinking: kernel.ThinkingLevel(j.Thinking),
		Mode: domain.Mode(j.Mode), ToolGroups: j.ToolGroups}
	for _, n := range j.Skills {
		s.Skills = append(s.Skills, domain.SkillName(n))
	}
	return s
}

type refJSON struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

func refOut(r domain.PresetRef) refJSON {
	return refJSON{Kind: string(r.Kind), ID: string(r.ID), Version: r.Version}
}

// agentJSON is one entry of the agent list.
type agentJSON struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Version  int64    `json:"version"`
	ReadOnly bool     `json:"read_only"`
	Spec     specJSON `json:"spec"`
}

func agentOut(v domain.PresetView) agentJSON {
	return agentJSON{ID: string(v.Ref.ID), Kind: string(v.Ref.Kind), Version: v.Ref.Version,
		ReadOnly: v.ReadOnly, Spec: specOut(v.Spec)}
}

type draftJSON struct {
	Tree    string   `json:"tree"`
	Base    refJSON  `json:"base"`
	Version int64    `json:"version"`
	Spec    specJSON `json:"spec"`
}

func draftOut(d domain.Draft) draftJSON {
	return draftJSON{Tree: string(d.Tree()), Base: refOut(d.Base()), Version: d.Version(), Spec: specOut(d.Spec())}
}

type skillJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Hash        string `json:"hash"`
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
		out.Skills = append(out.Skills, skillJSON{Name: string(s.Name), Description: s.Description,
			Source: string(s.Source), Hash: string(s.Hash)})
	}
	for _, p := range problems {
		out.Problems = append(out.Problems, skillProblemJSON{Name: string(p.Name), Source: string(p.Source), Error: p.Err.Error()})
	}
	return out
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
