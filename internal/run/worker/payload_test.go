package worker_test

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/run/app"
)

// A job payload that cannot be run is refused when it is made, and a stored
// one that cannot be read has no fence key, so work does not enqueue it.
func TestJobPayloadsRefuseWhatTheyCannotRun(t *testing.T) {
	t.Parallel()
	if _, err := app.EncodeAttempt(app.AttemptPayload{Run: "r1"}); !errors.Is(err, app.ErrBadPayload) {
		t.Fatalf("attempt without exec and branch: %v", err)
	}
	if key := app.AttemptFenceKey([]byte(`{}`)); key != "" {
		t.Fatalf("fence key of a bad payload = %q", key)
	}
	for _, bad := range []app.WakeJob{
		{Kind: app.WakeBranch, Branch: "b1"},
		{Kind: app.WakeBranch, Owner: "o1"},
		{Kind: "run", Owner: "o1", Branch: "b1"},
		{Kind: "other", Owner: "o1", Branch: "b1"},
	} {
		if _, err := app.EncodeWake(bad); !errors.Is(err, app.ErrBadPayload) {
			t.Errorf("EncodeWake(%+v): %v", bad, err)
		}
	}
}

func TestWakePayloadRoundTrips(t *testing.T) {
	t.Parallel()
	job := app.WakeJob{Kind: app.WakeBranch, Owner: "o1", Branch: "b1"}
	payload, err := app.EncodeWake(job)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := app.DecodeWake(payload); err != nil || back != job {
		t.Fatalf("round trip = %+v, %v", back, err)
	}
}
