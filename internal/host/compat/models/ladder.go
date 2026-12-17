package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// parseLadder reads a user's ladder, least thinking first: the rules are
// the domain's (domain.CheckLadder, old thinking.Ladder), answered with the
// old messages.
func parseLadder(words []string) ([]kernel.ThinkingLevel, error) {
	out := make([]kernel.ThinkingLevel, len(words))
	for i, s := range words {
		out[i] = kernel.ThinkingLevel(s)
	}
	var le *domain.LadderError
	if err := domain.CheckLadder(out); !errors.As(err, &le) {
		return out, err
	}
	switch {
	case errors.Is(le, domain.ErrLadderSize):
		return nil, fmt.Errorf("thinking_levels must have %d to %d levels", domain.MinLadder, domain.MaxLadder)
	case errors.Is(le, domain.ErrLadderWord):
		return nil, fmt.Errorf("thinking level %q: use lowercase letters, digits, - or _, at most 20", le.Level)
	case errors.Is(le, domain.ErrLadderAuto):
		return nil, fmt.Errorf("thinking level %q is reserved: auto lets the model decide and is offered beside every ladder", le.Level)
	case errors.Is(le, domain.ErrLadderRepeated):
		return nil, fmt.Errorf("thinking level %q is repeated", le.Level)
	default:
		return nil, fmt.Errorf("thinking level %q must come first", le.Level)
	}
}

// ladderField reads thinking_levels: raw nil (absent) is not set, null is
// set to follow the family (levels nil), a list is the user's ladder.
func ladderField(raw json.RawMessage) (set bool, levels []kernel.ThinkingLevel, err error) {
	if raw == nil {
		return false, nil, nil
	}
	var words []string
	if err := json.Unmarshal(raw, &words); err != nil {
		return false, nil, errLadderShape
	}
	if words == nil {
		return true, nil, nil
	}
	levels, err = parseLadder(words)
	return true, levels, err
}

// errLadderShape is the old message for a thinking_levels that is no list.
var errLadderShape = fmt.Errorf("thinking_levels must be null or a list of levels")

// thinkingOf is the thinking of the user's ladder levels: nil follows the
// family; a user ladder has no default, so unset sends nothing (main).
func thinkingOf(levels []kernel.ThinkingLevel) domain.ThinkingSupport {
	return domain.ThinkingSupport{Levels: levels}
}

// laddersOut are the old thinking_levels (the user's ladder, null while
// the model follows its family or does not output text) and
// official_thinking_levels (the family's, null for none or non-text models).
func laddersOut(key, referenceModel string, eff domain.Capabilities) (user, official []kernel.ThinkingLevel) {
	official = domain.OfficialThinkingForModel(key, referenceModel, eff)
	if eff.OutputsText() && !eff.Thinking.FollowsFamily() {
		user = slices.Clone(eff.Thinking.Levels)
	}
	return user, official
}
