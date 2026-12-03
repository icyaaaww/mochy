package app_test

import (
	"testing"

	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
)

// Retry on main gives retry, then main is deleted: regenerating retry and
// editing the old message it shares with main both still fork, under
// retry, the live branch whose path passes the fork point (old server:
// a fork needs only the message).
func TestForkPointOnDeletedBranch(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		main := r.idle(t, "1")
		a := r.admission()
		retry, err := a.Regenerate(ctx, p1, runapp.RegenerateInput{Branch: main.Branch, Key: "g1"})
		if err != nil {
			t.Fatal(err)
		}
		shared := firstNo(t, r.fx, main.Branch)
		focus(t, r.fx, retry.Branch, "m-retry")
		r.deleteBranch(t, main.Branch)

		again, err := a.Regenerate(ctx, p1, runapp.RegenerateInput{Branch: retry.Branch, Key: "g2"})
		if err != nil {
			t.Fatalf("regenerate after the fork point's branch was deleted: %v", err)
		}
		edit, err := a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.ForkAtNo(retry.Tree, shared), Key: "e1", Message: text("edit")})
		if err != nil {
			t.Fatalf("edit after the fork point's branch was deleted: %v", err)
		}
		for _, b := range []runapp.AdmitOutput{again, edit} {
			if b.Tree != retry.Tree || b.Branch == retry.Branch {
				t.Fatalf("fork %+v, want a new branch of %s", b, retry.Tree)
			}
			if e := env(t, r.fx, b.Branch); e.Focus().Machine != "m-retry" {
				t.Errorf("fork %s focus %v, want retry's: it hangs under retry", b.Branch, e.Focus())
			}
		}
		if got := firstNo(t, r.fx, again.Branch); got != shared {
			t.Errorf("regenerated branch starts at %d, want the shared message %d", got, shared)
		}
	})
}
