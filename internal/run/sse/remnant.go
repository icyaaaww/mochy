package sse

import (
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/runevent"
)

// roundRemnant emits or translates a stored round_remnant chunk. New clients
// (?profile=3&remnant=1) receive balanced closes followed by mochy.round_remnant;
// legacy clients receive a discard-and-replay sequence (with round_discard for
// both M1 and M2 before replaying so mid-sequence reconnects never duplicate M2).
// In both paths only the final frame carries the chunk SSE id, and e.reset()
// clears open round state so settle() and subsequent takeovers stay clean.
func (e *encoder) roundRemnant(raw json.RawMessage, id string) error {
	var rr runevent.RoundRemnant
	if err := json.Unmarshal(raw, &rr); err != nil {
		return fmt.Errorf("%w: round remnant: %w", errUndecodable, err)
	}
	if e.prog != nil {
		for _, cid := range rr.RemnantCallIDs {
			e.prog.settle(cid)
		}
		for _, c := range rr.KeepCalls {
			e.prog.open(c.Name, c.ID)
		}
	}
	if !e.silent {
		rr.KeepImages = runevent.SignRemnantImages(rr.KeepImages, e.sign)
		rr.RemnantImages = runevent.SignRemnantImages(rr.RemnantImages, e.sign)
	}

	if err := e.closeOpen(); err != nil {
		return err
	}
	if e.p3 && e.remnant {
		err := e.customOut(id, runevent.RoundRemnantName, rr)
		e.reset()
		return err
	}

	frames, err := runevent.ExpandRemnantLegacy(rr, RoundDiscardName, runevent.ImageContentName,
		func(msgID string, u runevent.Usage) (runevent.Event, error) {
			return runevent.NewCustom(runevent.MessageUsageName, runevent.MessageUsage{MessageID: msgID, Usage: u})
		})
	if err != nil {
		return err
	}
	for i, f := range frames {
		evID := ""
		if i == len(frames)-1 {
			evID = id
		}
		if err := e.out(evID, f); err != nil {
			return err
		}
	}
	e.reset()
	return nil
}
