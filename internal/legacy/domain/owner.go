package domain

import (
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
)

// ErrNoAccount: the old user has no account in the new deployment's
// identity mode, and the user's rows are not imported.
var ErrNoAccount = errors.New("legacy: old user has no account in this identity mode")

// Identity is how the new deployment authenticates: by OIDC with the
// issuer it is configured with, or as its one local subject.
type Identity struct {
	// Issuer is the configured OIDC issuer verbatim; empty is the single
	// user form.
	Issuer string
	// Single is the issuer and subject the single user form resolves to.
	SingleIssuer, SingleSubject string
}

// Account is the account an old user's rows are imported under. Owner is
// empty when the account is to be given a fresh Owner; Kept tells whether
// upstream keeps seeing the user's old hash.
type Account struct {
	Issuer, Subject string
	Owner           kernel.OwnerID
	Kept            bool
}

// AccountOf maps the old user id, the OIDC sub or "" when auth was off.
// Under OIDC a sub is the Owner when it is a well-formed id, so the user's
// hash (HMAC of the Owner) is the old one (HMAC of the sub); another sub
// gets a fresh Owner and a new hash. "" has no account under OIDC: the old
// server listed such rows to nobody once auth was on. In the single user
// form only "" is the user; a sub is a user of an OIDC deployment the
// single form never authenticates.
func AccountOf(id Identity, user string) (Account, error) {
	if id.Issuer == "" {
		if user != "" {
			return Account{}, ErrNoAccount
		}
		return Account{Issuer: id.SingleIssuer, Subject: id.SingleSubject}, nil
	}
	if user == "" {
		return Account{}, ErrNoAccount
	}
	a := Account{Issuer: id.Issuer, Subject: user}
	if o, err := kernel.ParseID[kernel.OwnerID](user); err == nil {
		a.Owner, a.Kept = o, true
	}
	return a, nil
}
