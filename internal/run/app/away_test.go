package app_test

import (
	"testing"
	"time"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
)

// An Ask committed through RecordResults freezes d.Away; with no presence
// the question is not due before askedAt plus the away timeout.
func TestRecordAskFreezesAwayPolicy(t *testing.T) {
	t.Parallel()
	const away = 10 * time.Minute
	both(t, func(t *testing.T, d fx) {
		d.Away = inboxdomain.AwayPolicy{AwayTimeout: away}
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 1)
		rs[0].Effect, rs[0].Approval = loopapp.EffectAsk, "m1"
		if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		q, ok := question(t, d, w, rs[0])
		if !ok {
			t.Fatal("no question")
		}
		if got := q.Policy().AwayTimeout; got != away {
			t.Fatalf("AwayTimeout = %s, want %s", got, away)
		}
		pres := inboxdomain.NewPresence(q.PresenceKey())
		if due := q.AskedAt().Add(away); !q.Deadline(pres).Equal(due) {
			t.Fatalf("deadline %s, want askedAt+away %s", q.Deadline(pres), due)
		}
		for _, tc := range []struct {
			name string
			at   time.Time
			due  bool
		}{
			{"asked", q.AskedAt(), false},
			{"before grace", q.AskedAt().Add(away - time.Second), false},
			{"deadline", q.Deadline(pres), true},
		} {
			if got := q.Due(tc.at, pres); got != tc.due {
				t.Errorf("%s: due %v, want %v", tc.name, got, tc.due)
			}
		}
	})
}
