// Package job holds execution's job handler Purge, of the
// execution.purge chain. execution/worker registers it.
package job

import "github.com/mochyai/mochy/internal/execution/app"

// ErrBadPayload: the item payload is not one of execution's.
var ErrBadPayload = app.ErrBadPayload
