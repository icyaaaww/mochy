package testkit

import (
	"bytes"
	"log"
	"log/slog"
	"sync"
	"testing"
)

// Logs is what the process's default logger wrote while a test captured it.
type Logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *Logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// String is everything logged so far, one text-handler line per record.
func (l *Logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// CaptureLogs sends the default slog logger, every level, to the returned
// Logs until the test ends. The default logger is process-wide, so a test
// that captures must not run in parallel with others. Setting a slog
// default also redirects the log package, which restoring the slog default
// does not undo, so cleanup restores both.
func CaptureLogs(tb testing.TB) *Logs {
	tb.Helper()
	l := &Logs{}
	prev, prevOut, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})))
	tb.Cleanup(func() {
		slog.SetDefault(prev)
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return l
}
