package kernel

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// ErrInvalidThinkingLevel reports a string that is no thinking level word.
var ErrInvalidThinkingLevel = errors.New("kernel: invalid thinking level")

// ThinkingLevel is how hard a model thinks before answering, shared by
// agent, model and run; "" is unset. Besides the canonical levels it may
// be ThinkingAuto, the model deciding for itself, or any word a user put
// on a model's ladder (main #151), sent to the model as it is.
type ThinkingLevel string

const (
	ThinkingAuto    ThinkingLevel = "auto"
	ThinkingOff     ThinkingLevel = "off"
	ThinkingMinimal ThinkingLevel = "minimal"
	ThinkingLow     ThinkingLevel = "low"
	ThinkingMedium  ThinkingLevel = "medium"
	ThinkingHigh    ThinkingLevel = "high"
	ThinkingXhigh   ThinkingLevel = "xhigh"
	ThinkingMax     ThinkingLevel = "max"
)

// ThinkingLevels lists every canonical level from least thinking to most.
// Auto is not one: it is no degree of thinking.
var ThinkingLevels = []ThinkingLevel{
	ThinkingOff, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXhigh, ThinkingMax,
}

var thinkingWord = regexp.MustCompile(`^[a-z0-9_-]{1,20}$`)

// ParseThinkingLevel reads a level word (old thinking.Parse): lowercase
// letters, digits, "-" and "_", 1 to 20 of them, auto included.
func ParseThinkingLevel(s string) (ThinkingLevel, error) {
	if !thinkingWord.MatchString(s) {
		return "", fmt.Errorf("%w: %q", ErrInvalidThinkingLevel, s)
	}
	return ThinkingLevel(s), nil
}

// Rank is l's place in ThinkingLevels; -1 for unset, auto and a user's
// own word.
func (l ThinkingLevel) Rank() int { return slices.Index(ThinkingLevels, l) }
