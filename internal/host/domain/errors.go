// Package domain holds the host rules: the form and axis table (Plan), the
// in-memory Process lifecycle and the derived deployment Capabilities.
package domain

import "errors"

var (
	// ErrFormNotInBinary: the binary does not support the chosen form.
	ErrFormNotInBinary = errors.New("host: form not supported by this binary")
	// ErrFormEngineMismatch: the form forbids the engine the DSN names.
	ErrFormEngineMismatch = errors.New("host: form does not allow this storage engine")
	// ErrUnknownDSNScheme: the DSN scheme names no engine.
	ErrUnknownDSNScheme = errors.New("host: unknown dsn scheme")
	// ErrAxisProviderNotAllowed: an axis value is outside the form's allowed set.
	ErrAxisProviderNotAllowed = errors.New("host: axis provider not allowed for form")
	// ErrMissingConfig: configuration the form requires is absent.
	ErrMissingConfig = errors.New("host: missing config")
	// ErrInvalidConfig: a configured value is outside its allowed range.
	ErrInvalidConfig = errors.New("host: invalid config")
	// ErrInvalidTransition: the Process state change is not allowed.
	ErrInvalidTransition = errors.New("host: invalid process transition")
	// ErrPlanNotBuilt: a DeploymentPlan was not built by Plan.
	ErrPlanNotBuilt = errors.New("host: deployment plan not built by Plan")
)
