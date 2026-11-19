package kit

import (
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
)

// ErrThinking: an old thinking value that is not null, a bool or a level.
var ErrThinking = errors.New("thinking must be null, auto or a level: lowercase letters, digits, - or _, at most 20")

// ThinkingOf reads an old thinking value as old thinking.Parse: null and
// "" are unset; the old switch's true is high and false off; a string is a
// level word (kernel.ParseThinkingLevel), auto and a ladder's own words
// included, kept as it is.
func ThinkingOf(v any) (kernel.ThinkingLevel, error) {
	switch v := v.(type) {
	case nil:
		return "", nil
	case bool:
		if v {
			return kernel.ThinkingHigh, nil
		}
		return kernel.ThinkingOff, nil
	case string:
		if v == "" {
			return "", nil
		}
		l, err := kernel.ParseThinkingLevel(v)
		if err != nil {
			return "", ErrThinking
		}
		return l, nil
	}
	return "", ErrThinking
}
