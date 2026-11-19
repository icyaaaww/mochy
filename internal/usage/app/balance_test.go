package app

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/mochyai/mochy/internal/usage/domain"
)

func metered(id domain.RequestID, grant int64) BeginInput {
	in := beginIn(id)
	in.Attribution.Price = domain.Price{Input: 10 * domain.MicroCredits}
	in.Metered = &Metered{Grant: grant}
	return in
}

// A metered Begin reads the balance in its own Tx: the first one grants
// it, one at or below zero refuses the request and writes nothing, and a
// balance that cannot be read refuses it with the storage error, not as
// spent. A Begin redone for a committed record is not admitted again.
// Finish charges what the request cost.
func TestBeginAdmitsAgainstTheBalance(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.mustBegin(t, metered("q1", 15))
	if b := e.db.balances["o1/c1"]; b != 15 {
		t.Fatalf("granted %d", b)
	}
	if err := e.finish.Do(ctx, FinishInput{RequestID: "q1", Usage: domain.TokenUsage{Known: true, Input: 2}}); err != nil {
		t.Fatal(err)
	}
	if b := e.db.balances["o1/c1"]; b != 15-20 {
		t.Fatalf("after the charge %d", b)
	}
	e.mustBegin(t, metered("q1", 15)) // the record exists: no admission
	rows := maps.Clone(e.db.rows)
	if err := e.begin.Do(ctx, metered("q2", 15)); !errors.Is(err, domain.ErrCreditsExhausted) {
		t.Fatalf("spent: %v", err)
	}
	if _, ok := e.db.recs["q2"]; ok || !maps.Equal(rows, e.db.rows) {
		t.Fatalf("a refused request left a record or view row")
	}
	down := errors.New("db down")
	e.db.balanceErr = down
	if err := e.begin.Do(ctx, metered("q3", 15)); !errors.Is(err, down) || errors.Is(err, domain.ErrCreditsExhausted) {
		t.Fatalf("unreadable: %v", err)
	}
	if err := e.begin.Do(ctx, beginIn("q4")); err != nil {
		t.Fatalf("an unmetered request reads no balance: %v", err)
	}
}
