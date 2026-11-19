package domain

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestBodyInterleavingsProperty(t *testing.T) {
	for seed := range uint64(100) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, seed+1))
			route := RouteRemote
			if rng.IntN(2) == 0 {
				route = RouteLocal
			}
			call, m := dispatchedCall(t, "exec.run", route)
			var prefix kernel.Seq
			if route == RouteLocal {
				prefix = kernel.Seq(rng.IntN(8))
				for seq := kernel.Seq(1); seq <= prefix; seq++ {
					f := Frame{From: m.ID(), Epoch: 5, CallID: call.ID(), Seq: seq}
					if got := Classify(call, 0, true, f); got.Kind != VerdictDeliver {
						t.Fatalf("memory verdict %+v", got)
					}
				}
			}
			var log []BodyChunk
			seen := map[kernel.Seq]bool{}
			epoch := Epoch(5)
			appendFrame := func(f Frame) {
				t.Helper()
				verdict := Classify(call, kernel.Seq(len(log)), false, f)
				if verdict.Kind < VerdictDeliver || verdict.Kind > VerdictGap {
					t.Fatalf("unknown verdict %+v", verdict)
				}
				before := call.Snapshot()
				if verdict.Kind != VerdictAppend {
					if call.Snapshot().BodyHead != before.BodyHead {
						t.Fatal("classification changed call")
					}
					return
				}
				if seen[f.Seq] {
					t.Fatalf("daemon seq %d stored twice", f.Seq)
				}
				if err := call.Rebase(verdict.Base, kernel.Seq(len(log))); err != nil {
					t.Fatal(err)
				}
				seq, ok := LogSeq(verdict.Base, f.Seq)
				if !ok {
					t.Fatal("accepted seq at or before base")
				}
				chunks, err := AppendChunks(call, kernel.Seq(len(log)), []BodyChunk{{Seq: seq, Data: f.Data, End: f.End}})
				if err != nil {
					t.Fatal(err)
				}
				log = append(log, chunks...)
				seen[f.Seq] = true
				for i, ch := range log {
					if ch.Seq != kernel.Seq(i+1) {
						t.Fatalf("log gap: %+v", log)
					}
				}
			}
			// The first resend after losing the memory waiter starts after its last ACK.
			appendFrame(Frame{From: m.ID(), Epoch: epoch, CallID: call.ID(), Seq: prefix + 1, Data: []byte("first")})
			for range 100 {
				seq := prefix + kernel.Seq(len(log)) + 1
				e := epoch
				switch rng.IntN(5) {
				case 0:
					seq--
				case 1:
					seq++
				case 2:
					e = 4
				case 3:
					epoch++
					e = epoch
				}
				appendFrame(Frame{From: m.ID(), Epoch: e, CallID: call.ID(), Seq: seq, Data: []byte("x")})
			}
			end := Completed()
			f := Frame{From: m.ID(), Epoch: epoch, CallID: call.ID(), Seq: prefix + kernel.Seq(len(log)) + 1, End: &end}
			appendFrame(f)
			appendFrame(f)
			ends := 0
			for _, ch := range log {
				if ch.End != nil {
					ends++
				}
			}
			if ends != 1 {
				t.Fatalf("%d Ends", ends)
			}
		})
	}
}
