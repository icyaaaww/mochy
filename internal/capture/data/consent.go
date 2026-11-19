package data

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/capture/app"
	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Consent implements app.ConsentRepo on capture_consent (the CAS version)
// and capture_consent_periods (one row per period).
type Consent struct{ db store.DB }

var _ app.ConsentStore = (*Consent)(nil)

func NewConsent(db store.DB) *Consent { return &Consent{db: db} }

func (c *Consent) Get(ctx context.Context, owner kernel.OwnerID) (domain.ConsentLedger, app.Version, error) {
	var (
		l   domain.ConsentLedger
		ver app.Version
	)
	err := c.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		var err error
		l, ver, err = readLedger(query.Of(rh), owner)
		return err
	})
	if err != nil {
		return domain.ConsentLedger{}, 0, fmt.Errorf("capture: consent %s: %w", owner, err)
	}
	return l, ver, nil
}

// GetIn is Get inside tx.
func (c *Consent) GetIn(tx store.Tx, owner kernel.OwnerID) (domain.ConsentLedger, app.Version, error) {
	l, ver, err := readLedger(query.Of(tx), owner)
	if err != nil {
		return domain.ConsentLedger{}, 0, fmt.Errorf("capture: consent %s: %w", owner, err)
	}
	return l, ver, nil
}

func readLedger(q query.Q, owner kernel.OwnerID) (domain.ConsentLedger, app.Version, error) {
	var ver int64
	err := q.QueryRow(`SELECT version FROM capture_consent WHERE owner = ?`, string(owner)).Scan(&ver)
	if errors.Is(err, store.ErrNotFound) {
		return domain.NewConsentLedger(owner), 0, nil
	}
	if err != nil {
		return domain.ConsentLedger{}, 0, err
	}
	ps, err := readPeriods(q, owner)
	if err != nil {
		return domain.ConsentLedger{}, 0, err
	}
	return domain.RestoreLedger(domain.LedgerSnapshot{Owner: owner, Periods: ps}), app.Version(ver), nil
}

func readPeriods(q query.Q, owner kernel.OwnerID) ([]domain.ConsentPeriod, error) {
	rows, err := q.Query(`SELECT opened_at, closed_at FROM capture_consent_periods WHERE owner = ? ORDER BY n`, string(owner))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ps []domain.ConsentPeriod
	for rows.Next() {
		var p domain.ConsentPeriod
		if err := rows.Scan(&p.From, &p.To); err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
	return ps, rows.Err()
}

// Save CASes the version and writes the periods evs opened or closed, then
// registers the pref Hint, all in one Tx; no evs means no Hint. A refused
// write rolls back everything, the Hint included.
func (c *Consent) Save(ctx context.Context, l domain.ConsentLedger, expected app.Version, evs []domain.ConsentEvent) error {
	var saveErr error
	err := c.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		saveErr = c.SaveIn(tx, l, expected, evs)
		return saveErr
	})
	if saveErr != nil {
		return saveErr
	}
	if err != nil {
		return fmt.Errorf("capture: save consent %s: %w", l.Owner(), err)
	}
	return nil
}

// SaveIn is Save inside tx; the Hint commits with tx.
func (c *Consent) SaveIn(tx store.Tx, l domain.ConsentLedger, expected app.Version, evs []domain.ConsentEvent) error {
	owner := l.Owner()
	err := c.saveIn(tx, l, expected, evs)
	if errors.Is(err, store.ErrVersionConflict) {
		return fmt.Errorf("%w: consent %s at %d", app.ErrVersionConflict, owner, expected)
	}
	if err != nil {
		return fmt.Errorf("capture: save consent %s: %w", owner, err)
	}
	return nil
}

func (c *Consent) saveIn(tx store.Tx, l domain.ConsentLedger, expected app.Version, evs []domain.ConsentEvent) error {
	if err := bumpVersion(tx, l.Owner(), expected); err != nil {
		return err
	}
	if err := writePeriods(tx, l, evs); err != nil {
		return err
	}
	if len(evs) == 0 {
		return nil
	}
	return publish(c.db.Hints(), tx, l.Owner())
}

func bumpVersion(tx store.Tx, owner kernel.OwnerID, expected app.Version) error {
	var (
		res query.Result
		err error
	)
	if expected == 0 {
		res, err = query.Of(tx).Exec(`INSERT INTO capture_consent (owner, version) VALUES (?, 1) ON CONFLICT DO NOTHING`, string(owner))
	} else {
		res, err = query.Of(tx).Exec(`UPDATE capture_consent SET version = ? WHERE owner = ? AND version = ?`,
			int64(expected)+1, string(owner), int64(expected))
	}
	if err != nil {
		return err
	}
	return query.ExpectOne(res)
}

// writePeriods maps each event onto its period row: OptIn appended the
// last period, OptOut closed it. n is the period's 1-based position.
func writePeriods(tx store.Tx, l domain.ConsentLedger, evs []domain.ConsentEvent) error {
	n := int64(len(l.Snapshot().Periods))
	owner := string(l.Owner())
	for _, ev := range evs {
		var (
			res query.Result
			err error
		)
		switch e := ev.(type) {
		case domain.ConsentOptedIn:
			res, err = query.Of(tx).Exec(`INSERT INTO capture_consent_periods (owner, n, opened_at, closed_at) VALUES (?, ?, ?, NULL)`,
				owner, n, e.At)
		case domain.ConsentOptedOut:
			res, err = query.Of(tx).Exec(`UPDATE capture_consent_periods SET closed_at = ? WHERE owner = ? AND n = ? AND closed_at IS NULL`,
				e.At, owner, n)
		default:
			return fmt.Errorf("capture: consent save got event %T", ev)
		}
		if err != nil {
			return err
		}
		if err := query.ExpectOne(res); err != nil {
			return fmt.Errorf("capture: consent period %d of %s: %w", n, owner, err)
		}
	}
	return nil
}
