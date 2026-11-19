package job_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/job"
)

// purger records the times it was asked to purge at.
type purger struct {
	at  []time.Time
	err error
}

func (p *purger) PurgeEnded(_ context.Context, now time.Time, limit int) (app.Purged, error) {
	if limit != app.PurgeBatch {
		return app.Purged{}, errors.New("limit is not the batch")
	}
	p.at = append(p.at, now)
	return app.Purged{}, p.err
}

type clock struct{ now time.Time }

func (c clock) Now() time.Time { return c.now }

func TestPurge(t *testing.T) {
	now := time.Date(2026, 10, 30, 12, 0, 42, 0, time.UTC)
	window := job.PurgeWindow(now)
	if want := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC); !window.Equal(want) {
		t.Fatalf("window %v, want %v", window, want)
	}
	dbDown := errors.New("database down")
	cases := []struct {
		name    string
		payload []byte
		err     error
		wantAt  int
		wantErr error
	}{
		{"one link", job.PurgePayload(window), nil, 1, nil},
		{"store error retries", job.PurgePayload(window), dbDown, 1, dbDown},
		{"empty", nil, nil, 0, job.ErrBadPayload},
		{"not a minute", []byte("soon"), nil, 0, job.ErrBadPayload},
	}
	for _, c := range cases {
		p := &purger{err: c.err}
		err := job.Purge(p, clock{now})(context.Background(), c.payload)
		if !errors.Is(err, c.wantErr) || (c.wantErr == nil && err != nil) || len(p.at) != c.wantAt {
			t.Errorf("%s: err %v, purged %v; want %v, %d", c.name, err, p.at, c.wantErr, c.wantAt)
		}
		if len(p.at) == 1 && !p.at[0].Equal(now) {
			t.Errorf("%s: purged at %v, want the clock's %v", c.name, p.at[0], now)
		}
	}
}
