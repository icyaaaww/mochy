package main

import (
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/lmittmann/tint"
)

// newLogger writes the client's log to w: compact tint lines on a terminal
// (colored unless NO_COLOR or TERM=dumb), plain slog text otherwise (a
// file, a pipe), so a saved log stays easy to grep.
func newLogger(w *os.File) *slog.Logger {
	t := detectTerm(w)
	return slog.New(newLogHandler(w, t.tty, t.color))
}

func newLogHandler(w io.Writer, tty, color bool) slog.Handler {
	if tty {
		return tint.NewHandler(w, &tint.Options{TimeFormat: time.DateTime, NoColor: !color, ReplaceAttr: redErrors})
	}
	return slog.NewTextHandler(w, nil)
}

// redErrors paints every error value red, whichever package logged it, so
// the code that logs needs no tint of its own.
func redErrors(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindAny {
		if _, ok := a.Value.Any().(error); ok {
			return tint.Attr(9, a)
		}
	}
	return a
}
