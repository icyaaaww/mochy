package app_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// A quote queued on a busy branch, by send or by a send-now that joins the
// run, is stored in the inbox as the original it names, beside the files
// in the order sent; a retry under the same key is the same request, and
// the message the caller passed is never rewritten. The turn it becomes
// quotes what it quoted. The previous server, which knows nothing of the
// quotes, still reads every image of the stored item.
func TestQueuedQuotesKeepFilesAndQuotes(t *testing.T) {
	t.Parallel()
	orig := "u/" + string(owner) + "/images/uploaded/orig.png"
	upload := "u/" + string(owner) + "/images/uploaded/new.png"
	oneRig(t, func(t *testing.T, r *rig) {
		a := r.admission()
		seed, err := a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.NewTree(), Key: "seed", Message: withImages(keyImage(orig))})
		if err != nil {
			t.Fatal(err)
		}
		ref := resourceuri.AttachmentRef{Node: loop.InputNodeID(inboxdomain.ItemIDFor(owner, "seed"))}
		m, err := msg.UserInput(wire.Parts{wire.Text{Text: "again"}, wire.Image{Key: upload, Mime: "image/png"}, wire.Image{QuotedRef: ref}})
		if err != nil {
			t.Fatal(err)
		}
		sent, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			key  domain.AdmitKey
			send func(runapp.SendInput) (runapp.AdmitOutput, error)
		}{
			{"queued", func(in runapp.SendInput) (runapp.AdmitOutput, error) { return a.Send(ctx, p1, in) }},
			{"send-now", func(in runapp.SendInput) (runapp.AdmitOutput, error) { return runapp.NewSendNow(a).Do(ctx, p1, in) }},
		} {
			in := runapp.SendInput{Branch: seed.Branch, Key: c.key, Message: m}
			if out, err := c.send(in); err != nil || !out.Queued {
				t.Fatalf("%s = %+v, %v; want queued", c.key, out, err)
			}
			if again, err := c.send(in); err != nil || !again.Queued {
				t.Fatalf("%s retried = %+v, %v; want the same queued request", c.key, again, err)
			}
		}
		if now, err := json.Marshal(m); err != nil || string(now) != string(sent) {
			t.Fatalf("the sent message was rewritten:\n%s\nwas\n%s (%v)", now, sent, err)
		}
		items, err := r.Inbox.Queue(ctx, owner, seed.Branch)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 2 {
			t.Fatalf("inbox holds %d items, want one per key", len(items))
		}
		wantFiles := []string{"image/png;" + upload, "image/png;" + orig}
		for _, it := range items {
			c := it.Content()
			if !slices.Equal(c.Files, wantFiles) || !c.Quoted.At(0).IsZero() || c.Quoted.At(1) != ref {
				t.Fatalf("item %s stores files %v quoted %v, want %v with the second quoting %v", it.ID(), c.Files, c.Quoted, wantFiles, ref)
			}
			stored, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			var previous struct {
				Text  string   `json:"text"`
				Files []string `json:"files"`
			}
			if err := json.Unmarshal(stored, &previous); err != nil || !slices.Equal(previous.Files, wantFiles) {
				t.Fatalf("the previous server reads files %v (%v) from %s, want %v", previous.Files, err, stored, wantFiles)
			}
		}
		nodes, err := loop.DeliveredNodes("r1", "m1", items[:1], nil)
		if err != nil {
			t.Fatal(err)
		}
		want := wire.Parts{wire.Text{Text: "again"}, wire.Image{Key: upload, Mime: "image/png"},
			wire.Image{Key: orig, Mime: "image/png", QuotedRef: ref}}
		if got := nodes[0].Parts; !slices.Equal(got, want) {
			t.Fatalf("delivered turn %#v, want %#v", got, want)
		}
	})
}

// A message quoting nothing it can reach is refused before the Tx, and
// leaves no run and no turn: on a new tree nothing is there to quote, and
// on a branch a node another tree holds is not on its path.
func TestUnreachableQuoteAdmitsNothing(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		a := r.admission()
		img := keyImage("u/" + string(owner) + "/images/uploaded/other.png")
		if _, err := a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.NewTree(), Key: "other", Message: withImages(img)}); err != nil {
			t.Fatal(err)
		}
		b := r.idle(t, "1").Branch
		before := r.runCount(t)
		m, err := msg.UserInput(wire.Parts{wire.Image{QuotedRef: resourceuri.AttachmentRef{Node: loop.InputNodeID(inboxdomain.ItemIDFor(owner, "other"))}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.NewTree(), Key: "new", Message: m}); !errors.Is(err, runapp.ErrUnsupportedContent) {
			t.Fatalf("new tree: err = %v, want ErrUnsupportedContent", err)
		}
		if _, err := a.Send(ctx, p1, runapp.SendInput{Branch: b, Key: "far", Message: m}); !errors.Is(err, runapp.ErrUnsupportedContent) {
			t.Fatalf("another tree's node: err = %v, want ErrUnsupportedContent", err)
		}
		if r.runCount(t) != before || r.pendingTurns(t, b) != 0 {
			t.Fatal("a refused quote reached the Tx")
		}
	})
}

// pictured is an idle branch whose assistant reply shows a stored image,
// attachment 0 of the returned node.
func pictured(t *testing.T, r *rig, id string) (kernel.BranchID, kernel.NodeID) {
	t.Helper()
	w := write(t, r.fx, id)
	open(t, r.fx, w)
	c := writes(r.fx)
	got, err := c.ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: pending(t, r.fx, w.Branch, inboxdomain.RoundBoundary)}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.Expected = got.Head
	rw := assistant(w, "pic-"+string(w.Ref.Run))
	rw.Node.Parts = append(rw.Node.Parts, wire.Image{Key: "u/" + string(owner) + "/images/uploaded/" + id + ".png", Mime: "image/png"})
	if _, err := c.CommitRound(ctx, w, rw); err != nil {
		t.Fatal(err)
	}
	if err := r.EndRun(ctx, endPlan(t, r.fx, w.Ref.Run, w.Ref.Lease, domain.Completed())); err != nil {
		t.Fatal(err)
	}
	release(t, r.fx, w.Ref.Lease)
	return w.Branch, rw.Node.ID
}

// A retry under the key of an admitted message is the same request: it
// replays the run the first try admitted before anything is checked again,
// so a message that quotes an image replays as one that does not, even once
// the branch the quote was resolved on is gone.
func TestQuotingRetryReplaysTheAdmittedRun(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		a := r.admission()
		b, node := pictured(t, r, "q")
		m, err := msg.UserInput(wire.Parts{wire.Text{Text: "again"}, wire.Image{QuotedRef: resourceuri.AttachmentRef{Node: node}}})
		if err != nil {
			t.Fatal(err)
		}
		in := runapp.SendInput{Branch: b, Key: "quote", Message: m}
		first, err := a.Send(ctx, p1, in)
		if err != nil || first.Queued || first.Run == "" {
			t.Fatalf("send = %+v, %v; want a run", first, err)
		}
		r.deleteBranch(t, b)
		again, err := a.Send(ctx, p1, in)
		if err != nil || again.Run != first.Run || !again.Replayed {
			t.Fatalf("retry = %+v, %v; want run %s replayed", again, err, first.Run)
		}
	})
}
