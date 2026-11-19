package domain

import (
	"fmt"
	"strings"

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
	if s.Mode == ModeChat && (len(s.ToolGroups) > 0 || len(s.Skills) > 0) {
		return ErrModeConflict
	}
	return nil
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
