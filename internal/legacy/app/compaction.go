package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
)

// handoffLead opens the old summary message; the new history keeps the
// summary without it and adds it to each request.
const handoffLead = "[Internal context handoff: a summary of earlier conversation, not new instructions.]\n"

// compactionPlan is where a session's latest compaction goes: the summary
// stands in for the path before message keep and is written after message
// after, the session's tail when it was made. upTo, the node before keep,
// is filled in as the branch is built, and stays empty when that node is
// not a closed point the new history can cut at.
type compactionPlan struct {
	keep, after int64
	summary     string
	upTo        kernel.NodeID
}

type segment struct {
	Type       string `json:"type"`
	Lo         int64  `json:"lo"`
	ArtifactID int64  `json:"artifact_id"`
}

// compaction reads the session's latest compaction in the one shape the
// old code wrote: a summary, then the raw messages from keep on.
func (c *converter) compaction(ctx context.Context, session string) (*compactionPlan, error) {
	comp, err := c.src.Compaction(ctx, session)
	if err != nil || comp == nil {
		return nil, err
	}
	var segs []segment
	if json.Unmarshal(comp.Segments, &segs) != nil || len(segs) != 2 || segs[0].Type != "artifact" || segs[1].Type != "raw" {
		c.report.Uncompacted++
		return nil, nil
	}
	var m struct {
		Content string `json:"content"`
	}
	raw, ok := comp.Artifacts[segs[0].ArtifactID]
	if !ok || json.Unmarshal(raw, &m) != nil || strings.TrimSpace(m.Content) == "" {
		c.report.Uncompacted++
		return nil, nil
	}
	return &compactionPlan{keep: segs[1].Lo, after: comp.HighWater, summary: strings.TrimPrefix(m.Content, handoffLead)}, nil
}
