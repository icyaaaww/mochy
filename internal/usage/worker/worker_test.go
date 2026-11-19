package worker_test

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/usage/app"
	"github.com/mochyai/mochy/internal/usage/domain"
	"github.com/mochyai/mochy/internal/usage/worker"
)

// repos is the attempt-end Tx's Repos. The embedded nil Repos supplies
// Tx(), which the hook never calls: it passes no fence.
type repos struct {
	app.Repos
	recs    map[domain.RequestID]*app.Versioned
	applied [][]domain.RollupDelta
	err     error
}

func (r *repos) Records() app.Records { return records{r} }
func (r *repos) Rollups() app.Rollups { return rollups{r} }

type records struct{ r *repos }

func (records) Get(context.Context, domain.RequestID) (*domain.UsageRecord, int64, error) {
	panic("the hook reads only through OpenByAttempt")
}

func (records) Insert(context.Context, *domain.UsageRecord) error { panic("the hook never inserts") }

func (s records) Save(_ context.Context, rec *domain.UsageRecord, ver int64) error {
	v := s.r.recs[rec.ID()]
	v.Record, v.Version = rec, ver+1
	return nil
}

func (s records) OpenByAttempt(_ context.Context, a domain.AttemptID) ([]app.Versioned, error) {
	if s.r.err != nil {
		return nil, s.r.err
	}
	var out []app.Versioned
	for _, v := range s.r.recs {
		if v.Record.Status() == domain.StatusOpen && v.Record.Attribution().AttemptID == a {
			out = append(out, *v)
		}
	}
	slices.SortFunc(out, func(x, y app.Versioned) int { return cmp.Compare(x.Record.ID(), y.Record.ID()) })
	return out, nil
}

type rollups struct{ r *repos }

func (s rollups) Apply(_ context.Context, ds []domain.RollupDelta) error {
	s.r.applied = append(s.r.applied, ds)
	return nil
}

var t0 = time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)

func open(t *testing.T, id string, ref kernel.LeaseRef) *app.Versioned {
	t.Helper()
	rec, _, err := domain.Begin(domain.RequestID(id), domain.Attribution{
		Owner: "o", AttemptID: domain.AttemptIDOf(ref), Purpose: "run",
		CatalogModelID: "m", ChannelID: "c", UpstreamModel: "up",
	}, t0)
	if err != nil {
		t.Fatal(err)
	}
	return &app.Versioned{Record: rec, Version: 1}
}

func TestOnAttemptEnd(t *testing.T) {
	ended, next := kernel.LeaseRef{Key: "w", Gen: 4}, kernel.LeaseRef{Key: "w", Gen: 5}
	finished := open(t, "q-done", ended)
	if _, _, err := finished.Record.Finish(domain.Finish{Outcome: domain.OutcomeCompleted}, t0); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		recs        []*app.Versioned
		err         error
		interrupted []domain.RequestID
		applies     int
	}{
		{"open records of the attempt", []*app.Versioned{open(t, "q-2", ended), open(t, "q-1", ended)}, nil,
			[]domain.RequestID{"q-1", "q-2"}, 1},
		{"other attempt and finished untouched", []*app.Versioned{open(t, "q-next", next), finished}, nil, nil, 0},
		{"nothing open", nil, nil, nil, 0},
		{"storage error", []*app.Versioned{open(t, "q-1", ended)}, errors.New("disk"), nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &repos{recs: map[domain.RequestID]*app.Versioned{}, err: tc.err}
			for _, v := range tc.recs {
				c := *v
				r.recs[v.Record.ID()] = &c
			}
			err := worker.OnAttemptEnd(t.Context(), r, ended, t0.Add(time.Minute))
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			var got []domain.RequestID
			for id, v := range r.recs {
				if v.Record.Status() == domain.StatusInterrupted {
					got = append(got, id)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.interrupted) || len(r.applied) != tc.applies {
				t.Fatalf("interrupted %v with %d applies, want %v with %d", got, len(r.applied), tc.interrupted, tc.applies)
			}
			if tc.applies == 1 && len(r.applied[0]) != len(tc.interrupted) {
				t.Fatalf("applied %d deltas, want one owner-hourly delta per record", len(r.applied[0]))
			}
		})
	}
}
