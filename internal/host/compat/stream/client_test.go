package stream

import (
	"net/http"
	"time"
)

// testClient is the client for the servers these tests start:
// http.DefaultClient has no timeout, so a handler that never answers would
// hold the test until the package timeout.
var testClient = &http.Client{Timeout: 30 * time.Second}
