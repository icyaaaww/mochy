package stream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/runevent"
)

func TestCompatRemnantTranslationSignedIDsAndTakeoverSafety(t *testing.T) {
	rr := runevent.RoundRemnant{
		KeepID:    "m1",
		RemnantID: "m2",
		KeepText:  "prefix",
		KeepCalls: []runevent.RemnantCall{
			{ID: "c0", Name: "Read", Args: `{"p":"a"}`},
		},
		KeepUsage:   &runevent.Usage{Input: 10, Output: 5, Total: 15},
		RemnantText: "cut tail",
		RemnantCalls: []runevent.RemnantCall{
			{ID: "c1", Name: "Write", Args: `{"p":`},
		},
		RemnantImages:  []runevent.RemnantImage{{ShownImage: runevent.ShownImage{Key: "k/tail.png", MIMEType: "image/png", Attach: resourceuri.AttachmentRef{Node: "m2", Index: 0}}}},
		RemnantCallIDs: []string{"c1"},
	}

	l := newLog(t).genStart(1, 0).openRound(1, "").
		ev(
			runevent.NewTextMessageStart("m1"),
			runevent.NewTextMessageContent("m1", "prefix"),
			runevent.NewToolCallStart("c0", "Read", "m1"),
			runevent.NewToolCallArgs("c0", `{"p":"a"}`),
			runevent.NewToolCallStart("c1", "Write", "m1"),
			runevent.NewToolCallArgs("c1", `{"p":`),
		).
		custom(runevent.RoundRemnantName, rr)

	// Simulate crash takeover on gen 2 after M1 committed, then tool result + final round.
	l.gen = 2
	l.add(domain.Chunk{Kind: domain.ChunkGenStart})
	l.ev(runevent.NewToolCallResult("res-c0", "c0", "file-a")).
		openRound(2, "m1").
		ev(
			runevent.NewTextMessageStart("m3"),
			runevent.NewTextMessageContent("m3", "done"),
			runevent.NewTextMessageEnd("m3"),
		).
		seal(completed)

	s := started
	s.Sign = func(_ context.Context, key string) (string, error) {
		return "/api/blob/" + key + "?sig=ok", nil
	}
	rec := httptest.NewRecorder()
	Serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil), s, Fresh(), (&follower{l: l}).follow)
	fs := parse(t, rec.Body.String())

	type disc struct {
		msg       string
		preserved bool
		id        int64
	}
	var discards []disc
	var sawSignedImg, sawUsage, sawM2, sawM1Replay bool
	idCount := map[int64]int{}
	for _, fr := range fs {
		if fr.id > 0 {
			idCount[fr.id]++
		}
		if fr.is(RoundDiscardName) {
			v := fr.ev["value"].(map[string]any)
			discards = append(discards, disc{
				msg:       v["message_id"].(string),
				preserved: v["preserved"].(bool),
				id:        fr.id,
			})
		}
		if fr.is(runevent.ImageContentName) {
			v := fr.ev["value"].(map[string]any)
			if v["messageId"] == "m2" && v["url"] == "/api/blob/k/tail.png?sig=ok" {
				sawSignedImg = true
			}
		}
		if fr.is(runevent.MessageUsageName) {
			v := fr.ev["value"].(map[string]any)
			if v["message_id"] == "m1" {
				sawUsage = true
			}
		}
		if fr.typ() == "TEXT_MESSAGE_CONTENT" && fr.ev["messageId"] == "m2" {
			sawM2 = true
		}
		if fr.typ() == "TEXT_MESSAGE_CONTENT" && fr.ev["messageId"] == "m1" && len(discards) >= 3 {
			sawM1Replay = true
		}
	}

	if len(discards) != 3 {
		t.Fatalf("discards = %+v, want exactly 3 [m1/false, m2/false, m2/true] (no spurious m1 discard on gen 2)", discards)
	}
	if discards[0].msg != "m1" || discards[0].preserved ||
		discards[1].msg != "m2" || discards[1].preserved ||
		discards[2].msg != "m2" || !discards[2].preserved {
		t.Fatalf("unexpected discard order: %+v", discards)
	}
	if discards[0].id > 0 || discards[1].id > 0 || discards[2].id > 0 {
		t.Fatalf("intermediate translated frames must carry no SSE id: %+v", discards)
	}
	if !sawSignedImg || !sawUsage || !sawM2 || !sawM1Replay {
		t.Fatalf("missing replay pieces: signedImg=%v usage=%v m2=%v m1Replay=%v", sawSignedImg, sawUsage, sawM2, sawM1Replay)
	}
	for id, n := range idCount {
		if n > 1 {
			t.Fatalf("SSE id %d appeared %d times; only the final translated frame may carry it", id, n)
		}
	}
}
