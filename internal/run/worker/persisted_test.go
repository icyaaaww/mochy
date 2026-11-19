package worker_test

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
)

// These stored forms predate Owner on attempts and the removal of the
// config schema field. Keep literal bytes independent of current encoders.
func TestRunPayloadsFromPreviousRelease(t *testing.T) {
	attempt, err := app.DecodeAttempt([]byte(`{"run":"r1","exec":"x1","branch":"b1"}`))
	if err != nil || attempt.Run != "r1" || attempt.Exec != "x1" || attempt.Branch != "b1" || attempt.Owner != "" {
		t.Fatalf("attempt %+v, %v", attempt, err)
	}
	if key := app.AttemptFenceKey([]byte(`{"run":"r1","exec":"x1","branch":"b1"}`)); key != kernel.WriterKey("b1") {
		t.Fatalf("fence %s", key)
	}
	wake, err := app.DecodeWake([]byte(`{"kind":"branch","owner":"o1","branch":"b1"}`))
	if err != nil || wake.Kind != app.WakeBranch || wake.Owner != "o1" || wake.Branch != "b1" {
		t.Fatalf("wake %+v, %v", wake, err)
	}
	intent, err := app.DecodeIntent([]byte(`{"task":"inspect","title":"Inspect","fork":true,"background":true,"call":"tool-1"}`))
	if err != nil || intent.Task != "inspect" || intent.Title != "Inspect" || !intent.Fork || !intent.Background || intent.Call != "tool-1" {
		t.Fatalf("intent %+v, %v", intent, err)
	}
	for _, raw := range []string{`{"v":1,"body":"e30=","hash":"AQ==","schema":1,"mode":"chat","fg_window":1000000000}`, `{"v":1,"body":"e30=","hash":"AQ==","mode":"chat","fg_window":1000000000}`} {
		cfg, mount, err := domain.DecodeTurnConfig([]byte(raw))
		if err != nil || string(cfg.Body) != "{}" || len(cfg.Hash) != 1 || cfg.Hash[0] != 1 || cfg.Mode != "chat" || cfg.FgWindow != time.Second || mount != nil {
			t.Fatalf("config %+v mount %v: %v", cfg, mount, err)
		}
	}
}
