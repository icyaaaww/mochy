package domain

import (
	"strings"

	"github.com/mochyai/mochy/internal/msg/wire"
)

type SummaryTiming uint8

const (
	SummaryNever SummaryTiming = iota
	SummaryAtRunStart
	SummaryAtRunEnd
)

type SummaryDecision struct {
	Timing       SummaryTiming
	CurrentTitle string
}

// Summarization decides whether and when a branch should summarize its title,
// and whether its current title should guide re-evaluation.
//
// Tool- and user-assigned titles are never replaced by automatic summaries.
// Primary lines summarize on Turn 1 (or Turn 2 when Turn 1 failed/stopped and
// left the raw 15-rune "..." placeholder), re-evaluate on Turn 3, and
// periodically every 5 turns thereafter (8, 13, 18, ...). Forked independent
// lines form at 3 post-fork turns and summarize at turns 3, 6, 11, 16, ....
func Summarization(isForkedLine bool, lineTurns int, source wire.TitleSource, currentTitle string) SummaryDecision {
	if wire.TitleSourceRank(source) > wire.TitleSourceRank(wire.TitleAuto) {
		return SummaryDecision{}
	}
	if lineTurns <= 0 {
		return SummaryDecision{}
	}
	timing := SummaryAtRunEnd
	if isForkedLine {
		if lineTurns != 3 && (lineTurns < 6 || (lineTurns-6)%5 != 0) {
			return SummaryDecision{}
		}
	} else {
		switch {
		case lineTurns == 1:
			timing = SummaryAtRunStart
		case lineTurns == 2 && isPlaceholderTitle(currentTitle):
		case lineTurns == 3, lineTurns >= 8 && (lineTurns-3)%5 == 0:
		default:
			return SummaryDecision{}
		}
	}
	current := strings.TrimSpace(currentTitle)
	if (!isForkedLine && lineTurns <= 1) || (isForkedLine && lineTurns <= 3) || isPlaceholderTitle(currentTitle) {
		current = ""
	}
	return SummaryDecision{Timing: timing, CurrentTitle: current}
}

func isPlaceholderTitle(title string) bool {
	return strings.HasSuffix(strings.TrimSpace(title), "...")
}
