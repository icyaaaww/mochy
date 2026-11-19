package domain

import (
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestPlanPurge(t *testing.T) {
	now := time.Unix(1_000_000_000, 0).UTC()
	old, recent := now.Add(-Retention-time.Hour), now.Add(-time.Hour)
	// deletedAt marks rows deleted at at, scheduled by PurgeDue; a zero at
	// is a delete the previous version wrote.
	deletedAt := func(m TreeMap, at time.Time, bs ...kernel.BranchID) TreeMap {
		for _, b := range bs {
			r := m.Rows[b]
			r.Deleted, r.DeletedAt = true, at
			if !at.IsZero() {
				r.PurgeAt = PurgeDue(at)
			}
			m.Rows[b] = r
		}
		return m
	}
	settled := func(b kernel.BranchID, at time.Time) PurgeTime { return PurgeTime{Branch: b, DeletedAt: at} }
	cases := []struct {
		name        string
		m           TreeMap
		treeDeleted bool
		want        PurgePlan
	}{
		{"nothing is purged before its retention",
			deletedAt(climbTree(), recent, "retry"), false, PurgePlan{Tree: "t"}},
		{"a due branch nothing forks from goes whole",
			deletedAt(climbTree(), old, "retry"), false,
			PurgePlan{Tree: "t", Steps: []PurgeStep{{Branch: "retry", Drop: true}}}},
		{"a due branch live branches fork from keeps the prefix they read",
			deletedAt(climbTree(), old, "main"), false,
			PurgePlan{Tree: "t", Steps: []PurgeStep{{Branch: "main", Keep: 3}}, Times: []PurgeTime{settled("main", old)}}},
		{"a deleted forker within its retention still holds its prefix",
			deletedAt(deletedAt(climbTree(), old, "main", "edit"), recent, "retry"), false,
			PurgePlan{Tree: "t", Steps: []PurgeStep{{Branch: "edit", Drop: true}, {Branch: "main", Keep: 3}},
				Times: []PurgeTime{settled("main", old)}}},
		{"a deleted tree goes children first, then its row",
			deletedAt(climbTree(), old, "main", "edit", "retry"), true,
			PurgePlan{Tree: "t", DropTree: true, Steps: []PurgeStep{
				{Branch: "edit", Drop: true}, {Branch: "retry", Drop: true}, {Branch: "main", Drop: true}}}},
		{"a deleted tree keeps its row while a branch of it waits",
			deletedAt(deletedAt(climbTree(), old, "main", "edit"), recent, "retry"), true,
			PurgePlan{Tree: "t", Steps: []PurgeStep{{Branch: "edit", Drop: true}, {Branch: "main", Keep: 3}},
				Times: []PurgeTime{settled("main", old)}}},
		{"a delete with no time is stamped now and waits",
			deletedAt(climbTree(), time.Time{}, "retry"), false,
			PurgePlan{Tree: "t", Times: []PurgeTime{{Branch: "retry", DeletedAt: now, PurgeAt: PurgeDue(now)}}}},
		{"a branch hanging on another keeps it, reading none of its log",
			deletedAt(sampleMap(), old, "b", "d"), false,
			PurgePlan{Tree: "t", Steps: []PurgeStep{{Branch: "d", Drop: true}, {Branch: "b", Keep: 0}},
				Times: []PurgeTime{settled("b", old)}}},
		{"a branch already cut back has no step",
			deletedAt(climbTree(grownRow("late", "main", ref("main", 4), 1, old)), old, "main"), false,
			PurgePlan{Tree: "t", Times: []PurgeTime{settled("main", old)}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PlanPurge(c.m, c.treeDeleted, now); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("plan\n got %+v\nwant %+v", got, c.want)
			}
		})
	}
}
