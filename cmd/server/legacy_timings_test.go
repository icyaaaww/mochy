package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/domain"
)

// TestOldTimingNames (17-added-restrictions P3 config row): the old server
// read its shutdown budget from server.shutdown_budget and the question away
// timeout from ask_user.timeout_seconds and engaged_timeout_seconds (910e189
// internal/conf/conf.go:223-228, :497-509, :51-53; cmd/server/main.go:562-563).
// Those fields still set the drain grace and the ask away timeouts, 0 keeps
// the default and a negative budget is refused. Which name wins is
// TestSettingsPrecedence's.
func TestOldTimingNames(t *testing.T) {
	dir := t.TempDir()
	file := func(name, body string) string {
		p := filepath.Join(dir, name+".yaml")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := file("old", "server:\n  shutdown_budget: 40s\nask_user:\n  timeout_seconds: 60\n  engaged_timeout_seconds: 900\n")
	zero := file("zero", "server:\n  shutdown_budget: 0s\nask_user:\n  timeout_seconds: 0\n  engaged_timeout_seconds: 0\n")
	negative := file("negative", "server: {shutdown_budget: -1s}\n")
	def := domain.DefaultTimings()
	fromFile := def
	fromFile.DrainGrace, fromFile.AskAway, fromFile.AskEngaged = 40*time.Second, 60*time.Second, 15*time.Minute
	tests := []struct {
		name    string
		file    string
		want    domain.Timings
		wantErr error
	}{
		{name: "file", file: old, want: fromFile},
		{name: "file zero keeps defaults", file: zero, want: def},
		{name: "file negative budget", file: negative, wantErr: domain.ErrInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseConfig([]string{"--state-dir", "/s", "--deploy-config", tt.file}, func(string) string { return "" }, io.Discard)
			if tt.wantErr != nil || err != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if got.Raw.Timings != tt.want {
				t.Errorf("timings = %+v, want %+v", got.Raw.Timings, tt.want)
			}
		})
	}
}
