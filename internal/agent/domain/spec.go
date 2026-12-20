package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/mochyai/mochy/internal/kernel"
)

// ValidateSpec checks the field formats and the chat-mode invariant. A name
// is any non-empty text (old agent_handler). An empty Model or Thinking is
// allowed; resolution fills or rejects them.
func ValidateSpec(s Spec) error {
	if s.Name == "" {
		return fmt.Errorf("%w: name %q", ErrInvalidSpec, s.Name)
	}
	if s.Mode != ModeChat && s.Mode != ModeAgent {
		return fmt.Errorf("%w: mode %q", ErrInvalidSpec, s.Mode)
	}
	if s.Thinking != "" {
		if _, err := kernel.ParseThinkingLevel(string(s.Thinking)); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidSpec, err)
		}
	}
	if err := unique("tool group", s.ToolGroups, func(g string) bool { return g != "" }); err != nil {
		return err
	}
	if err := unique("skill", s.Skills, func(n SkillName) bool { return n != "" }); err != nil {
		return err
	}
	if err := unique("memory section", s.MemorySections, validSectionName); err != nil {
		return err
	}
	if s.EnvPolicy != EnvPolicyDefault && s.EnvPolicy != EnvPolicyIsolated {
		return fmt.Errorf("%w: env_policy %q", ErrInvalidSpec, s.EnvPolicy)
	}
	if s.Mode == ModeChat && (len(s.ToolGroups) > 0 || len(s.Skills) > 0 || len(s.MemorySections) > 0) {
		return ErrModeConflict
	}
	return nil
}

// validSectionName reports whether name can be a memory section's directory:
// one path segment, nothing a path would read as another place, and no
// leading underscore, which memory keeps for names of its own. It accepts
// what memory/domain.SectionOfRelPath, the definition, lists as a section,
// so every section offered can be chosen.
func validSectionName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "_") {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool {
		return r == '/' || r == '\\' || r == ':' || unicode.IsControl(r)
	})
}

// KeepMemorySections is in with the memory sections of cur when in leaves
// them unset (nil), as a client that predates them does, and none when in
// is then a chat Spec, which may load none. An explicit empty list clears
// them. It runs before in is validated or cloned, which loses that
// difference.
func KeepMemorySections(in, cur Spec) Spec {
	if in.MemorySections != nil {
		return in
	}
	if in.Mode != ModeChat {
		in.MemorySections = slices.Clone(cur.MemorySections)
	}
	return in
}

func unique[T ~string](what string, xs []T, valid func(T) bool) error {
	seen := make(map[T]bool, len(xs))
	for _, x := range xs {
		if !valid(x) {
			return fmt.Errorf("%w: %s %q", ErrInvalidSpec, what, x)
		}
		if seen[x] {
			return fmt.Errorf("%w: duplicate %s %q", ErrInvalidSpec, what, x)
		}
		seen[x] = true
	}
	return nil
}

// IsBuiltinID reports whether id is in the built-in ID space.
func IsBuiltinID(id PresetID) bool { return strings.HasPrefix(string(id), BuiltinPrefix) }

// NewPresetID mints the ID of a user preset the server names: "agent_"
// and 32 hex digits, which ValidateUserPresetID accepts.
func NewPresetID() PresetID { return kernel.NewID[PresetID]("agent_") }

// ValidateUserPresetID rejects the reserved prefix and malformed IDs.
func ValidateUserPresetID(id PresetID) error {
	if IsBuiltinID(id) {
		return ErrReservedID
	}
	if _, err := kernel.ParseID[PresetID](string(id)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSpec, err)
	}
	return nil
}
