package wire

import (
	"testing"
	"time"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// Questions are asked with the operator's ask timings: unset away is the
// 30s default, unset engaged stays zero for the inbox's 30-minute default.
func TestAskPolicyFromTimings(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		tm   hostdomain.Timings
		want inboxdomain.AwayPolicy
	}{
		{hostdomain.Timings{}, inboxdomain.AwayPolicy{AwayTimeout: hostdomain.DefaultAskAway}},
		{hostdomain.Timings{AskAway: time.Minute, AskEngaged: 15 * time.Minute},
			inboxdomain.AwayPolicy{AwayTimeout: time.Minute, EngagedTimeout: 15 * time.Minute}},
	} {
		if got := askPolicy(c.tm); got != c.want {
			t.Errorf("askPolicy(%+v) = %+v, want %+v", c.tm, got, c.want)
		}
	}
}
