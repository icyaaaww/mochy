// Package domain holds the identity context's rules: accounts and their
// profile snapshot, the admin rule, the deployment's sessions and builtin
// credentials. It imports only stdlib and kernel.
package domain

import "errors"

var (
	ErrInvalidSubjectRef  = errors.New("identity/domain: invalid subject ref")
	ErrAlreadyInitialized = errors.New("identity/domain: credential already initialized")
	ErrNotInitialized     = errors.New("identity/domain: credential not initialized")
	ErrWeakPassword       = errors.New("identity/domain: weak password")
	ErrWrongPassword      = errors.New("identity/domain: wrong password")
	ErrSessionExpired     = errors.New("identity/domain: session expired")
	ErrInvalidDisplayName = errors.New("identity/domain: invalid display name")
	ErrAvatarNotOwned     = errors.New("identity/domain: avatar key outside owner profile prefix")
	ErrAvatarRejected     = errors.New("identity/domain: avatar type or size rejected")
	ErrInvalidTimeZone    = errors.New("identity/domain: invalid time zone")
	// ErrSubjectConflict reports a concurrent registration of the same
	// SubjectRef; re-reading once converges.
	ErrSubjectConflict = errors.New("identity/domain: subject already registered")
)
