package data

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// LoginStates implements identity.LoginStates.
type LoginStates struct{ db store.DB }

var _ identity.LoginStates = (*LoginStates)(nil)

func NewLoginStates(db store.DB) *LoginStates { return &LoginStates{db: db} }

func stateHash(state string) []byte {
	h := sha256.Sum256([]byte(state))
	return h[:]
}

func (l *LoginStates) Put(ctx context.Context, state string, st identity.LoginState, now time.Time) error {
	err := l.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		if _, err := query.Of(tx).Exec(`DELETE FROM identity_login_states WHERE expires_at <= ?`, now); err != nil {
			return err
		}
		_, err := query.Of(tx).Exec(`INSERT INTO identity_login_states (hash, verifier, return_to, expires_at)
			VALUES (?, ?, ?, ?)`, stateHash(state), st.Verifier, st.ReturnTo, st.ExpiresAt)
		return err
	})
	if err != nil {
		return fmt.Errorf("identity/data: put login state: %w: %w", identity.ErrUndetermined, err)
	}
	return nil
}

func (l *LoginStates) Take(ctx context.Context, state string, now time.Time) (identity.LoginState, error) {
	var st identity.LoginState
	err := l.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return query.Of(tx).QueryRow(`DELETE FROM identity_login_states WHERE hash = ? AND expires_at > ?
			RETURNING verifier, return_to, expires_at`, stateHash(state), now).Scan(&st.Verifier, &st.ReturnTo, &st.ExpiresAt)
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return identity.LoginState{}, fmt.Errorf("identity/data: take login state: %w", identity.ErrRejected)
	case err != nil:
		return identity.LoginState{}, fmt.Errorf("identity/data: take login state: %w: %w", identity.ErrUndetermined, err)
	}
	return st, nil
}
