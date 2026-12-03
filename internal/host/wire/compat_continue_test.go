package wire

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// Old TestContinueRejectedWhenBranchEndedNormally: "continue" on a branch
// whose last turn is a complete answer is refused with the old
// nothing_to_continue error, and it is only refused: the model is not
// called, the history is as it was, the branch's latest run is still the
// one that succeeded, and the branch takes the next message as any other.
func TestContinueRejectedWhenBranchEndedNormally(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("a complete answer"), fakeoai.Text("the next answer"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		first := p.send(p.chat("run-ended", "", "hi"))
		before := p.history(first.session)
		entry, _ := p.waitEntry(first.thread, first.session, func(e oldEntry) bool { return !e.Running && e.LatestRun != nil })

		cont := map[string]any{"runId": "run-continue", "sessionId": first.session, "continue": true, "messages": []any{}}
		fs := p.open(p.request(http.MethodPost, "/api/v1/chat", cont)).rest()
		end := fs[len(fs)-1]
		if end.typ() != "RUN_ERROR" || end.ev["code"] != "nothing_to_continue" {
			t.Fatalf("continue ends %v: %v", end.ev, types(fs))
		}
		for _, f := range fs {
			if f.typ() == "TEXT_MESSAGE_START" || f.typ() == "RUN_FINISHED" {
				t.Fatalf("a refused continue streamed %v", types(fs))
			}
		}
		if n := len(up.Requests()); n != 1 {
			t.Fatalf("the model saw %d requests, want only the first run's", n)
		}
		after := p.history(first.session)
		if len(after.Messages) != len(before.Messages) {
			t.Fatalf("history went from %d to %d messages", len(before.Messages), len(after.Messages))
		}
		now, _ := p.waitEntry(first.thread, first.session, func(e oldEntry) bool { return e.LatestRun != nil })
		if now.Running || now.LatestRun.RunID != entry.LatestRun.RunID || now.LatestRun.Status != entry.LatestRun.Status {
			t.Fatalf("latest run %+v running %v, was %+v", now.LatestRun, now.Running, entry.LatestRun)
		}

		next := p.send(p.chat("run-after", first.session, "and then"))
		if next.session != first.session || len(up.Requests()) != 2 {
			t.Fatalf("the branch did not take the next message: session %s, requests %d", next.session, len(up.Requests()))
		}
	})
}
