package domain

import "github.com/mochyai/mochy/internal/msg/redact"

// RedactSecrets replaces every secret-shaped token with [REDACTED_SECRET].
func RedactSecrets(text string) string { return redact.Secrets(text) }

// InputError is a caller error on a memory file path.
type InputError struct{ Err error }

func (e InputError) Error() string { return e.Err.Error() }
func (e InputError) Unwrap() error { return e.Err }
