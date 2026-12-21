package main

import (
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/lmittmann/tint"
	"github.com/mochyai/mochy/internal/obs"
)

// newLogger writes the client's log to w: compact tint lines on a terminal
// (colored unless NO_COLOR or TERM=dumb), plain slog text otherwise (a
// file, a pipe), so a saved log stays easy to grep. Verbose lowers the
// minimum level from Info to Debug so protocol-level operations appear.
func newLogger(w *os.File, verbose bool) *slog.Logger {
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	t := detectTerm(w)
	return slog.New(newLogHandler(w, t.tty, t.color, level))
}

func newLogHandler(w io.Writer, tty, color bool, level slog.Level) slog.Handler {
	var h slog.Handler
	if tty {
		h = tint.NewHandler(w, &tint.Options{Level: level, TimeFormat: time.DateTime, NoColor: !color, ReplaceAttr: redErrors})
	} else {
		h = slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})
	}
	return obs.NewLogHandler(h)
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
