package s3

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/aws/smithy-go"

	"github.com/mochyai/mochy/internal/blob"
)

// status is the HTTP status of an S3 error response, 0 for any other error.
func status(err error) int {
	var r interface{ HTTPStatusCode() int }
	if errors.As(err, &r) {
		return r.HTTPStatusCode()
	}
	return 0
}

// code is the S3 error code, "" when the error carries none (a HEAD
// response has no body).
func code(err error) string {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		return ae.ErrorCode()
	}
	return ""
}

// digestRefused reports S3 refusing the body against its declared checksum:
// AWS answers BadDigest, MinIO XAmzContentChecksumMismatch.
func digestRefused(err error) bool {
	switch code(err) {
	case "BadDigest", "XAmzContentChecksumMismatch", "InvalidDigest":
		return true
	}
	return false
}

// createErr maps the error of a create-only write. A refusal is definite
// only if no earlier attempt of the call may have written the object:
// after such a retry, a 412 may be refusing that attempt's own write.
func createErr(key string, err error, retried bool) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("s3: put %q: %w", key, err)
	case retried && (status(err) == http.StatusPreconditionFailed || digestRefused(err)):
		return fmt.Errorf("%w: put %q: %v", errUnknownOutcome, key, err)
	case status(err) == http.StatusPreconditionFailed:
		return fmt.Errorf("%w: %q", blob.ErrExists, key)
	case digestRefused(err):
		return fmt.Errorf("%w: %q refused by the store: %v", blob.ErrMismatch, key, err)
	}
	return fmt.Errorf("s3: put %q: %w", key, err)
}

// readErr maps the error of a read of key.
func readErr(op, key string, err error) error {
	switch {
	case status(err) == http.StatusNotFound || code(err) == "NoSuchKey":
		return fmt.Errorf("%w: %q", blob.ErrNotFound, key)
	case status(err) == http.StatusRequestedRangeNotSatisfiable:
		return fmt.Errorf("%w: %q", blob.ErrInvalidRange, key)
	}
	return fmt.Errorf("s3: %s %q: %w", op, key, err)
}
