package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// View names one of the three rollup views.
type View string

const (
	ViewOwnerHourly View = "owner_hourly"
	ViewTree        View = "tree"
	ViewRun         View = "run"
)

// Scope selects which records a run total covers. Rollup keys use Self and
// Lineage; Subtree is summed at query time along ParentRunID.
type Scope string

const (
	ScopeSelf    Scope = "self"
	ScopeLineage Scope = "lineage"
	ScopeSubtree Scope = "subtree"
)

// RollupKey is a row key of one view; fields a view does not use are zero.
//
//	ViewOwnerHourly: Owner, Hour, CatalogModelID, ChannelID
//	ViewTree:        Owner, TreeID, CatalogModelID
//	ViewRun:         RunID, Scope (Owner and, for Self, ParentRunID ride
//	                 along as row attributes for filtering and subtree sums)
type RollupKey struct {
	View           View
	Owner          kernel.OwnerID
	Hour           time.Time
	CatalogModelID string
	ChannelID      string
	TreeID         kernel.TreeID
	RunID          kernel.RunID
	Scope          Scope
	ParentRunID    kernel.RunID
}

// Counts are record counts by status; as a delta a field may be negative.
type Counts struct {
	Open, Interrupted, Completed, Failed, Cancelled int64
}

// Add returns the field-wise sum.
func (c Counts) Add(o Counts) Counts {
	return Counts{c.Open + o.Open, c.Interrupted + o.Interrupted, c.Completed + o.Completed,
		c.Failed + o.Failed, c.Cancelled + o.Cancelled}
}

func (c *Counts) bump(s Status, n int64) {
	switch s {
	case StatusOpen:
		c.Open += n
	case StatusInterrupted:
		c.Interrupted += n
	case StatusCompleted:
		c.Completed += n
	case StatusFailed:
		c.Failed += n
	case StatusCancelled:
		c.Cancelled += n
	}
}

// RollupDelta is the additive change of one view row.
type RollupDelta struct {
	Key    RollupKey
	Counts Counts
	Tokens Tokens
}

// RollupKeys lists every view row a record of a counts toward.
func RollupKeys(a Attribution, startedAt time.Time) []RollupKey {
	ks := []RollupKey{{View: ViewOwnerHourly, Owner: a.Owner, Hour: HourBucket(startedAt),
		CatalogModelID: a.CatalogModelID, ChannelID: a.ChannelID}}
	if a.TreeID != "" {
		ks = append(ks, RollupKey{View: ViewTree, Owner: a.Owner, TreeID: a.TreeID,
			CatalogModelID: a.CatalogModelID})
	}
	if l := a.Lineage; l.RunID != "" {
		ks = append(ks,
			RollupKey{View: ViewRun, Owner: a.Owner, RunID: l.RunID, Scope: ScopeSelf, ParentRunID: l.ParentRunID},
			RollupKey{View: ViewRun, Owner: a.Owner, RunID: l.RootRunID, Scope: ScopeLineage})
	}
	return ks
}

// RollupDeltas is the new contribution of t minus the old one, for every
// key of the record. Begin, Finish, Interrupt and upgrade all use it.
func RollupDeltas(t Transition) []RollupDelta {
	var c Counts
	c.bump(t.From.Status, -1)
	c.bump(t.To.Status, 1)
	tok := t.To.Usage.Counted().sub(t.From.Usage.Counted())
	if c == (Counts{}) && tok == (Tokens{}) {
		return nil
	}
	ks := RollupKeys(t.Attribution, t.StartedAt)
	ds := make([]RollupDelta, len(ks))
	for i, k := range ks {
		ds[i] = RollupDelta{Key: k, Counts: c, Tokens: tok}
	}
	return ds
}
