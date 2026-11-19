package domain

import (
	"fmt"
	"time"
	"unicode/utf8"
)

// PasswordHash is an opaque hash string carrying its algorithm id.
type PasswordHash string

// PasswordPolicy bounds a new password.
type PasswordPolicy struct{ MinChars int }

// DefaultPasswordPolicy requires at least 12 characters.
var DefaultPasswordPolicy = PasswordPolicy{MinChars: 12}

// CheckPassword checks length only.
func CheckPassword(p string, policy PasswordPolicy) error {
	if utf8.RuneCountInString(p) < policy.MinChars {
		return fmt.Errorf("%w: fewer than %d characters", ErrWeakPassword, policy.MinChars)
	}
	return nil
}

// CredentialState is the builtin credential's lifecycle state.
type CredentialState string

const (
	CredentialUninitialized CredentialState = ""
	CredentialActive        CredentialState = "active"
)

// BuiltinCredential is the deployment's single builtin login. The zero value
// is Uninitialized.
type BuiltinCredential struct {
	state   CredentialState
	subject string
	hash    PasswordHash
}

// CredentialInitialized is emitted when the credential is first set.
type CredentialInitialized struct{ Subject string }

// CredentialRotated is emitted on a password change; every session of the
// credential is revoked in the same Tx.
type CredentialRotated struct{ Subject string }

// CredentialSnapshot is the stored form of a BuiltinCredential.
type CredentialSnapshot struct {
	State   CredentialState
	Subject string
	Hash    PasswordHash
}

// RestoreCredential rebuilds a credential from storage.
func RestoreCredential(s CredentialSnapshot) BuiltinCredential {
	return BuiltinCredential{state: s.State, subject: s.Subject, hash: s.Hash}
}

// Snapshot returns the stored form.
func (c BuiltinCredential) Snapshot() CredentialSnapshot {
	return CredentialSnapshot{State: c.state, Subject: c.subject, Hash: c.hash}
}

func (c BuiltinCredential) State() CredentialState { return c.state }
func (c BuiltinCredential) Subject() string        { return c.subject }
func (c BuiltinCredential) Hash() PasswordHash     { return c.hash }

// Initialize activates an Uninitialized credential.
func (c *BuiltinCredential) Initialize(subject string, hash PasswordHash) (CredentialInitialized, error) {
	if c.state != CredentialUninitialized {
		return CredentialInitialized{}, ErrAlreadyInitialized
	}
	if subject == "" || hash == "" {
		return CredentialInitialized{}, fmt.Errorf("%w: empty subject or hash", ErrInvalidSubjectRef)
	}
	*c = BuiltinCredential{state: CredentialActive, subject: subject, hash: hash}
	return CredentialInitialized{Subject: subject}, nil
}

// ChangePassword replaces the hash; oldOK is the caller's verification of
// the current password.
func (c *BuiltinCredential) ChangePassword(oldOK bool, newHash PasswordHash) (CredentialRotated, error) {
	if c.state != CredentialActive {
		return CredentialRotated{}, ErrNotInitialized
	}
	if !oldOK {
		return CredentialRotated{}, ErrWrongPassword
	}
	c.hash = newHash
	return CredentialRotated{Subject: c.subject}, nil
}

// Issue begins a session of the credential's subject: builtin's login
// keeps the same session rows as every other interactive provider.
func (c BuiltinCredential) Issue(now time.Time) (Session, error) {
	if c.state != CredentialActive {
		return Session{}, ErrNotInitialized
	}
	return NewSession(SubjectRef{Issuer: SingleIssuer, Subject: c.subject}, now)
}

// ValidateSession checks a session row that exists against the credential.
func ValidateSession(s Session, cred BuiltinCredential, now time.Time) error {
	if cred.state != CredentialActive {
		return ErrNotInitialized
	}
	if s.Ref.Subject != cred.subject {
		return ErrSessionExpired
	}
	return s.Check(now)
}
