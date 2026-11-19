package worker_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Work keeps only an attempt's outcome, so the error behind a failed
// attempt is logged before it is dropped: a final one as an error, naming
// the item, its attempt and the run it drives, a retryable one as a
// warning. A lost lease is no failure and logs nothing.
//
// Not parallel: the default logger is process-wide.
func TestFailedAttemptIsLogged(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	attempt, err := app.EncodeAttempt(app.AttemptPayload{Run: "r1", Exec: "x1", Branch: "b1"})
	if err != nil {
		t.Fatal(err)
	}
	await, err := toolsapp.EncodeAwait(awaitPayload)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		kind    workdomain.KindName
		payload []byte
		err     error
		want    []string
	}{
		{"final attempt error", app.KindAttempt, attempt, errBoom,
			[]string{"level=ERROR", "kind=run.attempt", "item=item-1", "no=2", "run=r1", "retryable=false", "err=boom"}},
		{"retryable attempt error", app.KindAttempt, attempt, fmt.Errorf("commit round: %w", store.ErrRetryable),
			[]string{"level=WARN", "run=r1", "retryable=true", "err=\"commit round:"}},
		{"bad payload", app.KindAttempt, []byte(`{}`), nil,
			[]string{"level=ERROR", "run=\"\"", "retryable=false"}},
		{"final await error", toolsapp.KindAwait, await, errBoom,
			[]string{"level=ERROR", "kind=tools.await", "item=item-1", "err=boom"}},
		{"lost lease", app.KindAttempt, attempt, store.ErrLeaseLost, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			buf.Reset()
			u := &kindUses{err: c.err}
			lookup(t, kinds(u), c.kind).Handler.Handle(t.Context(), workapp.AttemptInput{ItemID: "item-1", Kind: c.kind,
				No: 2, Payload: c.payload, Lease: kernel.LeaseRef{Key: "k", Gen: 4}})
			logged := buf.String()
			if c.want == nil {
				if logged != "" {
					t.Fatalf("logged %q, want nothing", logged)
				}
				return
			}
			if strings.Count(logged, "\n") != 1 {
				t.Fatalf("logged %q, want one line", logged)
			}
			for _, w := range c.want {
				if !strings.Contains(logged, w) {
					t.Errorf("log %q lacks %q", logged, w)
				}
			}
		})
	}
}
