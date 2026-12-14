package testkit

import (
	"bytes"
	"log"
	"log/slog"
	"strings"
	"testing"
)

// A capture sees what the default logger writes during the test, and once
// the test ends slog and the log package write where they did before,
// never into the ended test's capture.
func TestCaptureLogsRecordsAndRestores(t *testing.T) {
	var outside bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&outside)
	t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) })

	var logs *Logs
	t.Run("capture", func(t *testing.T) {
		logs = CaptureLogs(t)
		slog.Debug("debug line", "k", "v1")
		slog.Error("error line", "k", "v2")
		for _, want := range []string{"debug line", "k=v1", "error line", "k=v2"} {
			if !strings.Contains(logs.String(), want) {
				t.Fatalf("capture %q lacks %q", logs, want)
			}
		}
		if outside.Len() != 0 {
			t.Fatalf("captured lines leaked out: %q", outside.String())
		}
	})
	slog.Warn("slog after")
	log.Print("log after")
	if got := logs.String(); strings.Contains(got, "after") {
		t.Fatalf("an ended capture still receives logs: %q", got)
	}
	for _, want := range []string{"slog after", "log after"} {
		if !strings.Contains(outside.String(), want) {
			t.Fatalf("restored output %q lacks %q", outside.String(), want)
		}
	}
}
