package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// CheckLadder holds old thinking.Ladder's rules (main #151): 2 to 10 words,
// none auto, none repeated, off only first; any word, not only kernel's.
func TestCheckLadder(t *testing.T) {
	l := func(ls ...kernel.ThinkingLevel) []kernel.ThinkingLevel { return ls }
	cases := []struct {
		name   string
		levels []kernel.ThinkingLevel
		err    error
		level  kernel.ThinkingLevel
	}{
		{"user words", l("off", "fast", "deep"), nil, ""},
		{"minimal", l("minimal", "low", "high"), nil, ""},
		{"ten", l("a", "b", "c", "d", "e", "f", "g", "h", "i", "j"), nil, ""},
		{"one", l("high"), ErrLadderSize, ""},
		{"eleven", l("a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"), ErrLadderSize, ""},
		{"no word", l("low", "Very Deep"), ErrLadderWord, "Very Deep"},
		{"auto", l("low", "auto"), ErrLadderAuto, "auto"},
		{"repeated", l("low", "low"), ErrLadderRepeated, "low"},
		{"off later", l("low", "off"), ErrLadderOffFirst, "off"},
	}
	for _, c := range cases {
		err := CheckLadder(c.levels)
		var le *LadderError
		if !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%s: %v, want %v", c.name, err, c.err)
			continue
		}
		if err != nil && (!errors.As(err, &le) || le.Level != c.level) {
			t.Errorf("%s: level of %v, want %q", c.name, err, c.level)
		}
	}
}
