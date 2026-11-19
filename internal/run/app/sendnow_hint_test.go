package app_test

import (
	"context"
	"testing"
	"time"

	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
)

// A send-now on a running branch announces the run with its commit, so
// the process driving it, this one or a peer, moves the tool batch in
// progress; a send-now that admits on an idle branch announces nothing
// (old TestSendNowIsAnnouncedWithItsCommit).
func TestSendNowIsAnnouncedWithItsCommit(t *testing.T) {
	t.Parallel()
	rigs(t, func(t *testing.T, r *rig) {
		hctx, cancel := context.WithCancel(ctx)
		defer cancel()
		hints := r.DB.Hints().Subscribe(hctx, loop.SendNowTopic)
		idle := r.idle(t, "1")
		if _, err := r.sendNow().Do(ctx, p1, runapp.SendInput{Branch: idle.Branch, Key: "idle", Message: text("hi")}); err != nil {
			t.Fatal(err)
		}
		out, _ := r.admitOn(t, "k1")
		if _, err := r.sendNow().Do(ctx, p1, runapp.SendInput{Branch: out.Branch, Key: "now", Message: text("now")}); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case h := <-hints:
				if h.IsResync() {
					continue
				}
				if string(h.Payload) != string(out.Exec) {
					t.Fatalf("announced %q; want only the running run %s", h.Payload, out.Exec)
				}
				return
			case <-time.After(5 * time.Second):
				t.Fatal("send-now was not announced")
			}
		}
	})
}
