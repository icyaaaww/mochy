package domain

import (
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestSummarization(t *testing.T) {
	cases := []struct {
		name   string
		forked bool
		turns  int
		source wire.TitleSource
		cur    string
		want   SummaryTiming
	}{
		{"primary turn 1", false, 1, wire.TitleAuto, "raw...", SummaryAtRunStart},
		{"primary turn 2 skip when summarized", false, 2, wire.TitleAuto, "Session naming", SummaryNever},
		{"primary turn 2 fallback when placeholder", false, 2, wire.TitleAuto, "raw opening...", SummaryAtRunEnd},
		{"primary turn 3", false, 3, wire.TitleAuto, "Session naming", SummaryAtRunEnd},
		{"primary turn 4 skip", false, 4, wire.TitleAuto, "Session naming", SummaryNever},
		{"primary turn 8", false, 8, wire.TitleAuto, "Session naming", SummaryAtRunEnd},
		{"primary turn 13", false, 13, wire.TitleAuto, "Session naming", SummaryAtRunEnd},
		{"primary empty source turn 1", false, 1, "", "raw...", SummaryAtRunStart},
		{"primary tool locked", false, 3, wire.TitleTool, "Agent title", SummaryNever},
		{"primary user locked", false, 1, wire.TitleUser, "Manual...", SummaryNever},
		{"forked turn 2 skip", true, 2, wire.TitleAuto, "fork...", SummaryNever},
		{"forked turn 3", true, 3, wire.TitleAuto, "fork...", SummaryAtRunEnd},
		{"forked turn 4 skip", true, 4, wire.TitleAuto, "Fork topic", SummaryNever},
		{"forked turn 6", true, 6, wire.TitleAuto, "Fork topic", SummaryAtRunEnd},
		{"forked turn 11", true, 11, wire.TitleAuto, "Fork topic", SummaryAtRunEnd},
		{"forked tool locked", true, 6, wire.TitleTool, "Fork topic", SummaryNever},
		{"forked user locked", true, 3, wire.TitleUser, "Manual fork", SummaryNever},
	}
	for _, tc := range cases {
		if got := Summarization(tc.forked, tc.turns, tc.source, tc.cur).Timing; got != tc.want {
			t.Errorf("%s: Summarization(%v, %d, %q, %q) = %v, want %v", tc.name, tc.forked, tc.turns, tc.source, tc.cur, got, tc.want)
		}
	}
}

func TestSummarizationCurrentTitle(t *testing.T) {
	if got := Summarization(false, 1, wire.TitleAuto, "raw prefix...").CurrentTitle; got != "" {
		t.Fatalf("primary turn 1 included current title %q", got)
	}
	if got := Summarization(false, 2, wire.TitleAuto, "raw prefix...").CurrentTitle; got != "" {
		t.Fatalf("primary turn 2 placeholder included current title %q", got)
	}
	if got := Summarization(false, 3, wire.TitleAuto, "Session naming").CurrentTitle; got != "Session naming" {
		t.Fatalf("primary turn 3 = %q", got)
	}
	if got := Summarization(true, 3, wire.TitleAuto, "fork prefix...").CurrentTitle; got != "" {
		t.Fatalf("forked turn 3 included current title %q", got)
	}
	if got := Summarization(true, 6, wire.TitleAuto, "Fork topic").CurrentTitle; got != "Fork topic" {
		t.Fatalf("forked turn 6 = %q", got)
	}
}
