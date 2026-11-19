package domain

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// SkillFront is a SKILL.md's decoded front matter. The yaml tags name the
// keys for the decoder in agent/app; keys not listed here are ignored.
type SkillFront struct {
	Name          string            `yaml:"name"`
	Description   string            `yaml:"description"`
	License       string            `yaml:"license"`
	Compatibility string            `yaml:"compatibility"`
	AllowedTools  string            `yaml:"allowed-tools"`
	Metadata      map[string]string `yaml:"metadata"`
}

// NewSkill builds a skill from a decoded SKILL.md. Only a missing name or
// description fails (old ValidateSkill); a name breaking the naming rules or
// differing from its directory loads, with SkillWarnings. Hash covers the
// raw content.
func NewSkill(src SkillSource, content []byte, f SkillFront, body string) (Skill, error) {
	name := SkillName(f.Name)
	switch {
	case name == "":
		return Skill{}, fmt.Errorf("%w: name is required", ErrSkillManifest)
	case f.Description == "":
		return Skill{}, fmt.Errorf("%w: %q has no description", ErrSkillManifest, name)
	}
	sum := sha256.Sum256(content)
	return Skill{Name: name, Description: f.Description, Source: src,
		Hash: ContentHash(hex.EncodeToString(sum[:])), AllowedTools: strings.Join(ParseAllowedTools(f.AllowedTools), " "),
		NoModelInvocation: f.Metadata["disable-model-invocation"] == "true", Body: body}, nil
}

// ParseAllowedTools splits the space-separated allowed-tools value as
// written, a pattern such as "Bash(git:*)" included (old ParseAllowedTools).
func ParseAllowedTools(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return strings.Fields(raw)
}

// MergeCatalog joins global and user skills; a user skill shadows a global
// one of the same name. The result is sorted by name.
func MergeCatalog(global, user []Skill) []Skill {
	byName := make(map[SkillName]Skill, len(global)+len(user))
	for _, s := range global {
		byName[s.Name] = s
	}
	for _, s := range user {
		byName[s.Name] = s
	}
	out := make([]Skill, 0, len(byName))
	for _, s := range byName {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Skill) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// Soft limits of a skill; breaking one is a warning, not a load failure
// (old biz/skill.go).
const (
	maxNameLen        = 64
	maxDescriptionLen = 1024
	maxCompatLen      = 500
	maxBodyLen        = 20000
)

// skillNameRE is the naming rule a skill name should follow: lowercase
// letters, digits and hyphens, no hyphen at either end.
var skillNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// SkillWarnings lists the soft rules a parsed skill in directory dir
// breaks, each wrapping ErrSkillWarning (old ValidateSkill): a name over
// 64 characters, off the naming rule, with consecutive hyphens or
// differing from its directory; an over-long description, compatibility
// or body.
func SkillWarnings(dir string, s Skill, f SkillFront, body string) []error {
	var out []error
	warn := func(format string, args ...any) {
		out = append(out, fmt.Errorf("%w: "+format, append([]any{ErrSkillWarning}, args...)...))
	}
	if len(s.Name) > maxNameLen {
		warn("name %q exceeds %d characters", s.Name, maxNameLen)
	}
	if !skillNameRE.MatchString(string(s.Name)) {
		warn("name %q does not match required pattern (lowercase alphanumeric and hyphens)", s.Name)
	}
	if strings.Contains(string(s.Name), "--") {
		warn("name %q contains consecutive hyphens", s.Name)
	}
	if dir != "" && dir != string(s.Name) {
		warn("name %q does not match directory %q", s.Name, dir)
	}
	if len(s.Description) > maxDescriptionLen {
		warn("%q description exceeds %d characters", s.Name, maxDescriptionLen)
	}
	if len(f.Compatibility) > maxCompatLen {
		warn("%q compatibility exceeds %d characters", s.Name, maxCompatLen)
	}
	if len(body) > maxBodyLen {
		warn("%q body is %d characters; consider splitting it into referenced files", s.Name, len(body))
	}
	return out
}
