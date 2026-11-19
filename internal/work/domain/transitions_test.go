package domain

import (
	"errors"
	"testing"
)

type command struct {
	name string
	run  func(it *Item) error
}

var (
	cmdClaim = command{"Claim", func(it *Item) error {
		_, err := it.Claim(lease(5), "h2", at(0))
		return err
	}}
	cmdTakeOver = command{"TakeOver", func(it *Item) error {
		_, err := it.TakeOver(lease(5), "h2", at(0))
		return err
	}}
	cmdEnd = command{"End", func(it *Item) error {
		_, err := it.End(lease(1), Outcome{Kind: OutcomeSucceeded}, at(0))
		return err
	}}
	cmdWake = command{"Wake", func(it *Item) error {
		_, err := it.Wake(at(-1))
		return err
	}}
	cmdReschedule = command{"Reschedule", func(it *Item) error {
		_, err := it.Reschedule(at(1))
		return err
	}}
	cmdVoid = command{"Void", func(it *Item) error {
		_, err := it.Void(at(0))
		return err
	}}
)

// TestTransitionTable runs every command against every state.
func TestTransitionTable(t *testing.T) {
	states := []struct {
		name string
		make func(*testing.T) *Item
	}{
		{"Scheduled", newScheduled},
		{"Running", newRunning},
		{"Parked", newParked},
		{"Succeeded", newSucceeded},
		{"Dead", newDead},
		{"Cancelled", newCancelled},
	}
	type want struct {
		state ItemState
		err   error
	}
	table := map[string]map[string]want{
		"Scheduled": {"Claim": {Running, nil}, "TakeOver": {Scheduled, ErrNotClaimable},
			"End": {Scheduled, ErrStaleAttempt}, "Wake": {Scheduled, nil},
			"Reschedule": {Scheduled, nil}, "Void": {Cancelled, nil}},
		"Running": {"Claim": {Running, ErrNotClaimable}, "TakeOver": {Running, nil},
			"End": {Succeeded, nil}, "Wake": {Running, nil},
			"Reschedule": {Running, nil}, "Void": {Running, ErrNotVoidable}},
		"Parked": {"Claim": {Parked, ErrNotClaimable}, "TakeOver": {Parked, ErrNotClaimable},
			"End": {Parked, ErrStaleAttempt}, "Wake": {Scheduled, nil},
			"Reschedule": {Scheduled, nil}, "Void": {Parked, ErrNotVoidable}},
	}
	for _, term := range []string{"Succeeded", "Dead", "Cancelled"} {
		st := map[string]ItemState{"Succeeded": Succeeded, "Dead": Dead, "Cancelled": Cancelled}[term]
		table[term] = map[string]want{"Claim": {st, ErrTerminal}, "TakeOver": {st, ErrTerminal},
			"End": {st, ErrTerminal}, "Wake": {st, ErrTerminal},
			"Reschedule": {st, ErrTerminal}, "Void": {st, ErrTerminal}}
	}
	cmds := []command{cmdClaim, cmdTakeOver, cmdEnd, cmdWake, cmdReschedule, cmdVoid}
	for _, s := range states {
		for _, c := range cmds {
			t.Run(s.name+"/"+c.name, func(t *testing.T) {
				w := table[s.name][c.name]
				it := s.make(t)
				err := c.run(it)
				if !errors.Is(err, w.err) {
					t.Fatalf("err = %v, want %v", err, w.err)
				}
				if it.State() != w.state {
					t.Fatalf("state = %v, want %v", it.State(), w.state)
				}
			})
		}
	}
}
