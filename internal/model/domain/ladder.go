package domain

import (
	"errors"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
)

// MinLadder and MaxLadder bound a user's ladder (old thinking.Ladder).
const (
	MinLadder = 2
	MaxLadder = 10
)

// The rules a user's ladder breaks, inside a *LadderError.
var (
	ErrLadderSize     = errors.New("model: thinking ladder size")
	ErrLadderWord     = errors.New("model: thinking level is no word")
	ErrLadderAuto     = errors.New("model: auto is no ladder level")
	ErrLadderRepeated = errors.New("model: repeated thinking level")
	ErrLadderOffFirst = errors.New("model: off must come first")
)

// LadderError names the rule a ladder breaks and, but for its size, the
// level that breaks it.
type LadderError struct {
	Err   error
	Level kernel.ThinkingLevel
}

func (e *LadderError) Error() string {
	if e.Level == "" {
		return e.Err.Error()
	}
	return e.Err.Error() + ": " + string(e.Level)
}

func (e *LadderError) Unwrap() error { return e.Err }

// CheckLadder checks a user's ladder, least thinking first (old
// thinking.Ladder): MinLadder to MaxLadder distinct level words, any word
// a user chooses, off only first. auto is never a level of a ladder: it is
// a request, not a degree.
func CheckLadder(levels []kernel.ThinkingLevel) error {
	if len(levels) < MinLadder || len(levels) > MaxLadder {
		return &LadderError{Err: ErrLadderSize}
	}
	for i, l := range levels {
		switch _, err := kernel.ParseThinkingLevel(string(l)); {
		case err != nil:
			return &LadderError{Err: ErrLadderWord, Level: l}
		case l == kernel.ThinkingAuto:
			return &LadderError{Err: ErrLadderAuto, Level: l}
		case slices.Contains(levels[:i], l):
			return &LadderError{Err: ErrLadderRepeated, Level: l}
		case l == kernel.ThinkingOff && i > 0:
			return &LadderError{Err: ErrLadderOffFirst, Level: l}
		}
	}
	return nil
}
