package app

import "strings"

// An upstream can echo the credential in its failure. Keep the typed cause
// for classification, but remove the key before errors reach notices or logs.
func (a *attempt) redact(err error) error {
	key := a.key.Reveal()
	message := err.Error()
	if key == "" || !strings.Contains(message, key) {
		return err
	}
	return &redactedError{cause: err, message: strings.ReplaceAll(message, key, "[REDACTED]")}
}

type redactedError struct {
	cause   error
	message string
}

func (e *redactedError) Error() string { return e.message }
func (e *redactedError) Unwrap() error { return e.cause }
