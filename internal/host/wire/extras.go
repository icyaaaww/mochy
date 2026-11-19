package wire

import (
	"log/slog"
	"sync"
)

// logWriteDrop logs an Extras key the history write discards because no
// codec covers it: that key is lost for good, so a new provider field
// shows up here at once. Each (origin, key) is logged once per process,
// since a client that sets the key sets it on every reply; only the key
// and the message's origin are logged, never the value.
func logWriteDrop(log *slog.Logger) func(origin, key string) {
	var seen sync.Map
	return func(origin, key string) {
		if _, dup := seen.LoadOrStore([2]string{origin, key}, struct{}{}); dup {
			return
		}
		log.Warn("wire: an extras key no codec covers is dropped from history", "origin", origin, "key", key)
	}
}
