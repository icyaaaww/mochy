package main

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/mochyai/mochy/internal/host/data/logfile"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/obs"
)

// parseLevel reads the old server.log_level names; empty is info.
func parseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(s) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("%w: log level %q (debug, info, warn or error)", domain.ErrInvalidConfig, s)
}

// openLog builds the process logger: stderr, and the rotated file when one
// is set (the old fanout to stdout and lumberjack; stdout here carries the
// announcement only). close closes the file.
func openLog(c logConfig, stderr io.Writer) (l *slog.Logger, file logfile.Config, close func() error, err error) {
	level, err := parseLevel(c.Level)
	if err != nil {
		return nil, file, nil, err
	}
	opts := &slog.HandlerOptions{Level: level}
	handler := func(w io.Writer) slog.Handler {
		if strings.EqualFold(c.Format, "json") {
			return slog.NewJSONHandler(w, opts)
		}
		return slog.NewTextHandler(w, opts)
	}
	if c.File.Path == "" {
		return slog.New(obs.NewLogHandler(handler(stderr))), file, func() error { return nil }, nil
	}
	file = c.File.WithDefaults()
	f, err := logfile.Open(file, wallclock.Clock{})
	if err != nil {
		return nil, file, nil, err
	}
	return slog.New(obs.NewLogHandler(slog.NewMultiHandler(handler(stderr), handler(f)))), file, f.Close, nil
}
