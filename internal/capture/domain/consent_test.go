package domain

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func at(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

func TestConsentLedger(t *testing.T) {
	type op struct {
		in bool
		at int
	}
	tests := []struct {
		name    string
		ops     []op
		events  int
		on      bool
		yes, no []int
	}{
		{name: "zero value opted out", no: []int{0, 100}},
		{name: "opt in", ops: []op{{true, 10}}, events: 1, on: true, yes: []int{10, 1000}, no: []int{9}},
		{name: "opt in twice is a no-op", ops: []op{{true, 10}, {true, 20}}, events: 1, on: true, yes: []int{10}},
		{name: "opt out without period is a no-op", ops: []op{{false, 10}}, no: []int{10}},
		{name: "half open period", ops: []op{{true, 10}, {false, 20}}, events: 2, yes: []int{10, 19}, no: []int{20, 25}},
		{name: "opt out before From clamps to From", ops: []op{{true, 10}, {false, 5}}, events: 2, no: []int{5, 10, 11}},
		{name: "opt in before last boundary clamps", ops: []op{{true, 10}, {false, 20}, {true, 15}}, events: 3, on: true, yes: []int{15, 19, 20}},
		{name: "two periods", ops: []op{{true, 10}, {false, 20}, {true, 30}, {false, 40}}, events: 4, yes: []int{15, 35}, no: []int{25, 45}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l := NewConsentLedger("o1")
			n := 0
			for _, o := range tc.ops {
				if o.in {
					n += len(l.OptIn(at(o.at)))
				} else {
					n += len(l.OptOut(at(o.at)))
				}
			}
			if n != tc.events {
				t.Errorf("events = %d, want %d", n, tc.events)
			}
			if on, _ := l.On(); on != tc.on {
				t.Errorf("On = %v, want %v", on, tc.on)
			}
			l = RestoreLedger(l.Snapshot())
			for _, s := range tc.yes {
				if !l.ConsentedAt(at(s)) {
					t.Errorf("ConsentedAt(%d) = false", s)
				}
			}
			for _, s := range tc.no {
				if l.ConsentedAt(at(s)) {
					t.Errorf("ConsentedAt(%d) = true", s)
				}
			}
		})
	}
}
