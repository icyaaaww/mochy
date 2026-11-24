package app

import (
	"context"
	"log/slog"
	"strings"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// LoadedSkill is a live-loaded, formatted skill returned by
// LiveCatalog.LoadSkills.
type LoadedSkill struct {
	Name     string
	BasePath string
	Content  string
}

// LiveCatalog reads live saved agent presets and model-visible skill summaries
// for round-boundary context reconciliation without freezing them at admission.
type LiveCatalog struct {
	presets Presets
	skills  skillReader
}

func NewLiveCatalog(p Presets, g GlobalSkills, u UserSkills) *LiveCatalog {
	return &LiveCatalog{presets: p, skills: skillReader{global: g, user: u}}
}

// ListPresetsAt returns owner's described saved agent presets in list order,
// reading on the caller's store.Snapshot with zero extra transactions.
func (c *LiveCatalog) ListPresetsAt(sn store.Snapshot, owner kernel.OwnerID) ([]wire.PresetSummary, error) {
	if c.presets == nil {
		return nil, nil
	}
	user, err := c.presets.ListAt(sn, owner)
	if err != nil {
		return nil, err
	}
	var out []wire.PresetSummary
	for _, v := range domain.ListAgents(nil, user) {
		if d := strings.Join(strings.Fields(v.Spec.Description), " "); d != "" {
			out = append(out, wire.PresetSummary{ID: string(v.Ref.ID), Name: v.Spec.Name, Description: d})
		}
	}
	return out, nil
}

// ListSkills returns model-visible summaries of the skills named in allowlist
// (user shadowing global), sorted by name. Skills marked
// disable-model-invocation are excluded. An empty allowlist performs no I/O.
// When reading user skills fails in whole or in part, resolved readable skills
// are still returned alongside the unresolved skill names and the store error.
func (c *LiveCatalog) ListSkills(ctx context.Context, owner kernel.OwnerID, allowlist []string) ([]wire.SkillSummary, []string, error) {
	if len(allowlist) == 0 {
		return nil, nil, nil
	}
	names := make([]domain.SkillName, 0, len(allowlist))
	seen := make(map[domain.SkillName]bool, len(allowlist))
	for _, raw := range allowlist {
		n := domain.SkillName(raw)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		names = append(names, n)
	}
	skills, missing, err := c.skills.liveCatalogOf(ctx, owner, names)
	if err != nil && len(skills) == 0 && len(missing) == 0 {
		return nil, nil, err
	}
	var out []wire.SkillSummary
	for _, s := range skills {
		if s.NoModelInvocation {
			continue
		}
		out = append(out, wire.SkillSummary{Name: string(s.Name), Description: s.Description})
	}
	var unresolved []string
	if len(missing) > 0 {
		unresolved = make([]string, len(missing))
		for i, n := range missing {
			unresolved[i] = string(n)
		}
	}
	return out, unresolved, err
}

// LoadSkills loads the live rendered <skill_content> and base path of each
// requested skill in names allowed by allowlist, preserving names order and
// deduplicating. It reads each backing source at most once, skips missing or
// broken manifests (logging a warning on broken manifests), and falls back to
// global skills on user-store errors (returning any resolved global skills
// alongside the user-store error if a wanted skill is absent from global).
func (c *LiveCatalog) LoadSkills(ctx context.Context, owner kernel.OwnerID, allowlist, names []string) ([]LoadedSkill, error) {
	if len(allowlist) == 0 || len(names) == 0 {
		return nil, nil
	}
	allowed := make(map[domain.SkillName]bool, len(allowlist))
	for _, raw := range allowlist {
		if n := domain.SkillName(raw); n != "" {
			allowed[n] = true
		}
	}
	wanted := make([]domain.SkillName, 0, len(names))
	seen := make(map[domain.SkillName]bool, len(names))
	for _, raw := range names {
		n := domain.SkillName(raw)
		if n == "" || !allowed[n] || seen[n] {
			continue
		}
		seen[n] = true
		wanted = append(wanted, n)
	}
	if len(wanted) == 0 {
		return nil, nil
	}

	user, userErr := c.skills.userFiles(ctx, owner)
	if userErr != nil {
		if ctx.Err() != nil {
			return nil, userErr
		}
		slog.WarnContext(ctx, "agent: list user skills", "owner", owner, "err", userErr)
	}
	global := c.skills.globalFiles()

	var out []LoadedSkill
	var unresolvedErr error
	for _, n := range wanted {
		f, ok := find(user, n)
		src := domain.SourceUser
		if !ok {
			f, ok = find(global, n)
			src = domain.SourceGlobal
		}
		if !ok {
			if userErr != nil && unresolvedErr == nil {
				unresolvedErr = userErr
			}
			continue
		}
		s, err := parseSkillFile(src, f)
		if err != nil {
			slog.WarnContext(ctx, "agent: skip invalid skill", "owner", owner, "skill", n, "source", src, "err", err)
			continue
		}
		out = append(out, LoadedSkill{
			Name:     string(n),
			BasePath: f.BasePath,
			Content: FormatSkillContent(Activation{
				Name:      n,
				Body:      s.Body,
				BasePath:  f.BasePath,
				Resources: f.ResolveResources(),
			}),
		})
	}
	return out, unresolvedErr
}
