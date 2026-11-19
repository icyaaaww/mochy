package load

import "fmt"

// ListSettleP95LimitMS is the acceptance line for the activity list: the
// p95, over the runs of one concurrency level, of the time from a turn's
// RUN_FINISHED to the list showing it settled. Old and new measured 277 and
// 406 ms at 64 conversations on the loaded development laptop (one run each,
// 2026-11-14); an idle host read 25.3 and 23.4 ms. The line sits above the
// measured loaded host with room for its noise and below the seconds a
// polling list would take.
const ListSettleP95LimitMS = 1000

// ListSettleProblems are the levels whose median list-settle p95 is over
// the line, or that have 0 samples behind it: no runs, or runs that never
// measured a list-settle delay.
func ListSettleProblems(levels []Level) []string {
	var out []string
	for _, l := range levels {
		samples := 0
		for _, m := range l.Runs {
			samples += m.ListSamples
		}
		s, ok := l.Summary["list_settle_p95_ms"]
		if len(l.Runs) == 0 || samples == 0 || !ok {
			out = append(out, fmt.Sprintf("%s at %d conversations: list settle p95 has 0 samples",
				l.System, l.Conversations))
			continue
		}
		if s.Median > ListSettleP95LimitMS {
			out = append(out, fmt.Sprintf("%s at %d conversations: list settle p95 %.0f ms over the %.0f ms line",
				l.System, l.Conversations, s.Median, float64(ListSettleP95LimitMS)))
		}
	}
	return out
}
