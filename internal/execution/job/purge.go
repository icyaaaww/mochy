package job

import (
	"context"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
)

// PurgeKind is the kind of the execution.purge chain. Each link is the
// minute it is due in; ending, it queues the next minute's link (old
// execution_commit.go purgeKind), so a process joining at boot with the
// current minute meets the chain's own link instead of starting another.
const PurgeKind = "execution.purge"

// PurgeEvery is the spacing of the chain's links.
const PurgeEvery = time.Minute

// Purger runs one link; *app.Service satisfies it.
type Purger interface {
	PurgeEnded(ctx context.Context, now time.Time, limit int) (app.Purged, error)
}

// Clock dates a link's purge; kernel.Clock satisfies it.
type Clock interface{ Now() time.Time }

// PurgeWindow is the minute of the link that holds at.
func PurgeWindow(at time.Time) time.Time { return at.UTC().Truncate(PurgeEvery) }

// PurgePayload is the payload of the link of window: the minute itself,
// which is also its dedupe key.
func PurgePayload(window time.Time) []byte { return []byte(window.UTC().Format(time.RFC3339)) }

// Purge returns the handler of one execution.purge link. An error is a
// database failure: work retries the link and, once out of retries, the
// chain still goes on with the next minute's link.
func Purge(p Purger, clock Clock) func(ctx context.Context, payload []byte) error {
	return func(ctx context.Context, payload []byte) error {
		if _, err := time.Parse(time.RFC3339, string(payload)); err != nil {
			return fmt.Errorf("%s payload %q: %w", PurgeKind, payload, ErrBadPayload)
		}
		_, err := p.PurgeEnded(ctx, clock.Now(), app.PurgeBatch)
		return err
	}
}
