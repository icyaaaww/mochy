//go:build darwin || linux

package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mochyai/mochy/internal/host/data/logfile"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
)

// openLog adds the rotated file logs/desktop.log of the state directory to
// stderr and makes it the default slog output, with the server's rotation
// defaults. A second launch that hands off appends its report there too.
func openLog(stateDir string) (close func() error, err error) {
	path := logFile(stateDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := logfile.Open(logfile.Config{Path: path}.WithDefaults(), wallclock.Clock{})
	if err != nil {
		return nil, err
	}
	stderr = io.MultiWriter(os.Stderr, f)
	slog.SetDefault(slog.New(slog.NewTextHandler(stderr, nil)))
	return f.Close, nil
}

// logFile is the state directory's log, absolute when the directory is.
func logFile(stateDir string) string {
	return filepath.Join(stateDir, "logs", "desktop.log")
}
