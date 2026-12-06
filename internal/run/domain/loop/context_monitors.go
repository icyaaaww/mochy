package loop

import (
	"strings"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// MonitorFullRefreshNodes is the number of non-superseded conversation nodes
// committed after a monitor's last full <monitor-task> notice in the current
// Compaction Segment before the next delivery refreshes to the full notice.
const MonitorFullRefreshNodes = 20

// MonitorTaskAge returns, for each monitor whose last full <monitor-task>
// notice lies within the last MonitorFullRefreshNodes non-superseded nodes of
// the current Compaction Segment, how many non-superseded nodes have elapsed
// after that notice (0 means the last node in the segment is the full notice;
// values are strictly < MonitorFullRefreshNodes).
//
// Checking both Display metadata (wire.MonitorNoticeID) and the server-emitted
// <monitor-task> tag ensures:
//   - user messages cannot spoof a monitor notice (they have no monitor Display),
//   - untrusted monitor output cannot spoof <monitor-task> (all '<' are XML-escaped),
//   - if compaction drops the earlier full notice while keeping a later slim
//     notice in the tail, the next fire still re-emits <monitor-task> cleanly.
func MonitorTaskAge(entries []wire.PathEntry, seg *convdomain.SegmentView) map[string]int {
	start := 0
	if activeSeg, segIdx := activeSegmentOf(entries, seg); activeSeg != nil && segIdx >= 0 {
		start = segIdx + 1
	}
	var ages map[string]int
	elapsed := 0
	for i := len(entries) - 1; i >= start && elapsed < MonitorFullRefreshNodes; i-- {
		n, ok := entries[i].Entry.(wire.Node)
		if !ok || n.Superseded {
			continue
		}
		recordMonitorTaskAge(&ages, n, elapsed)
		elapsed++
	}
	return ages
}

// MonitorTaskAgeFromNodes is MonitorTaskAge over an already segment-bounded
// slice of non-superseded wire.Node entries, oldest first.
func MonitorTaskAgeFromNodes(nodes []wire.Node) map[string]int {
	var ages map[string]int
	elapsed := 0
	for i := len(nodes) - 1; i >= 0 && elapsed < MonitorFullRefreshNodes; i-- {
		n := nodes[i]
		if n.Superseded {
			continue
		}
		recordMonitorTaskAge(&ages, n, elapsed)
		elapsed++
	}
	return ages
}

func recordMonitorTaskAge(ages *map[string]int, n wire.Node, elapsed int) {
	if n.Role != wire.RoleUser {
		return
	}
	id := wire.MonitorNoticeID(n.Display)
	if id == "" {
		return
	}
	if _, ok := (*ages)[id]; ok {
		return
	}
	if nodeHasMonitorTask(n) {
		if *ages == nil {
			*ages = map[string]int{}
		}
		(*ages)[id] = elapsed
	}
}

func nodeHasMonitorTask(n wire.Node) bool {
	for _, p := range n.Parts {
		if t, ok := p.(wire.Text); ok && strings.Contains(t.Text, "<monitor-task") {
			return true
		}
	}
	return false
}
