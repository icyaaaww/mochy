package domain

import "time"

// FetchRedirects is how many redirects WebFetch follows. FetchTimeout
// bounds one WebFetch (910e189 firecrawl.go:27). ReleaseTimeout bounds a
// background release of a finished process (82fdca2 local_executions.go
// endExecution, dbWriteTimeout). WorldRetry is how long a call waits before
// it asks a world that is temporarily unreachable again.
const (
	FetchRedirects = 5
	FetchTimeout   = 70 * time.Second
	ReleaseTimeout = 30 * time.Second
	WorldRetry     = time.Second
)
