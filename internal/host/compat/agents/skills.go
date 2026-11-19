package agents

import (
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
)

// registryTools is the old {tools}: every tool group switch this process
// offers, by old name.
func (d *deps) registryTools(w http.ResponseWriter, _ *http.Request) {
	tools := d.groups.registry()
	if tools == nil {
		tools = []string{}
	}
	kit.JSON(w, http.StatusOK, map[string][]string{"tools": tools})
}

// visible is the owner's skill catalog, user shadowing global, in name
// order. A failing user listing still gives the global catalog.
func (d *deps) visible(w http.ResponseWriter, r *http.Request) ([]domain.Skill, bool) {
	p, ok := d.principal(w, r)
	if !ok {
		return nil, false
	}
	skills, _, err := d.skills.Do(r.Context(), p)
	if err != nil {
		d.internal(w, r, err)
		return nil, false
	}
	return skills, true
}

// registrySkills is the old {skills: names}.
func (d *deps) registrySkills(w http.ResponseWriter, r *http.Request) {
	skills, ok := d.visible(w, r)
	if !ok {
		return
	}
	names := make([]string, 0, len(skills))
	for _, s := range skills {
		names = append(names, string(s.Name))
	}
	kit.JSON(w, http.StatusOK, map[string][]string{"skills": names})
}

type catalogEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// skillCatalog is the old Tier 1 catalog {skills: [{name, description}]},
// without the skills marked disable-model-invocation (old
// SkillRegistry.Catalog); registrySkills still names them.
func (d *deps) skillCatalog(w http.ResponseWriter, r *http.Request) {
	skills, ok := d.visible(w, r)
	if !ok {
		return
	}
	out := make([]catalogEntry, 0, len(skills))
	for _, s := range skills {
		if !s.NoModelInvocation {
			out = append(out, catalogEntry{Name: string(s.Name), Description: s.Description})
		}
	}
	kit.JSON(w, http.StatusOK, map[string][]catalogEntry{"skills": out})
}

// detailOut is the old SkillDetailResponse.
type detailOut struct {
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

// skillDetail is the old Tier 2 detail of one visible skill; one whose
// SKILL.md does not parse was never loaded, so it is not found either.
func (d *deps) skillDetail(w http.ResponseWriter, r *http.Request) {
	p, ok := d.principal(w, r)
	if !ok {
		return
	}
	s, err := d.skills.Get(r.Context(), p, domain.SkillName(r.PathValue("name")))
	switch {
	case errors.Is(err, domain.ErrUnknownSkill), errors.Is(err, domain.ErrSkillManifest):
		fail(w, http.StatusNotFound, "skill not found")
	case err != nil:
		d.internal(w, r, err)
	default:
		kit.JSON(w, http.StatusOK, detailOut{Name: string(s.Name), Description: s.Description, Instruction: s.Instruction,
			BasePath: s.BasePath, License: s.License, Compatibility: s.Compatibility, Metadata: s.Metadata,
			AllowedTools: s.AllowedTools, Resources: s.Resources})
	}
}
