package domain

import "time"

// OfflineRetry is how long a call waits for an offline machine before it
// is tried again; it does not count against a retry budget, since a
// machine may stay offline long.
const OfflineRetry = 30 * time.Second

// UnsentRetry is how long a call waits before it is sent again after a
// connection did not take it: the connection may not have noticed it is
// dead yet, and writing to it again without pause would spin.
const UnsentRetry = time.Second
