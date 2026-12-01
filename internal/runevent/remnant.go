package runevent

import "log/slog"

// SignRemnantImages signs stored image keys in a RoundRemnant snapshot using
// sign, logging and omitting images that fail to sign. When sign is nil, in is
// returned unchanged.
func SignRemnantImages(in []RemnantImage, sign func(string) (string, error)) []RemnantImage {
	if len(in) == 0 || sign == nil {
		return in
	}
	out := make([]RemnantImage, 0, len(in))
	for _, img := range in {
		if img.Key != "" {
			u, err := sign(img.Key)
			if err != nil {
				slog.Warn("runevent: sign remnant image failed", "key", img.Key, "err", err)
				continue
			}
			if u != "" {
				img.URL = u
				out = append(out, img)
			}
		} else if img.URL != "" {
			out = append(out, img)
		}
	}
	return out
}

// ExpandRemnantLegacy translates a RoundRemnant snapshot into the ordered
// legacy event sequence: discard(KeepID, false) -> discard(RemnantID, false)
// -> replay Remnant -> discard(RemnantID, true) -> replay Keep. usageEvent
// formats KeepUsage into the caller's wire shape (native or compat).
func ExpandRemnantLegacy(rr RoundRemnant, discardName, imageName string,
	usageEvent func(msgID string, u Usage) (Event, error)) ([]Event, error) {
	var out []Event
	addCustom := func(name string, v any) error {
		ev, err := NewCustom(name, v)
		if err != nil {
			return err
		}
		out = append(out, ev)
		return nil
	}
	if err := addCustom(discardName, map[string]any{"message_id": rr.KeepID, "preserved": false}); err != nil {
		return nil, err
	}
	if err := addCustom(discardName, map[string]any{"message_id": rr.RemnantID, "preserved": false}); err != nil {
		return nil, err
	}
	if err := appendRemnantMessage(&out, imageName, rr.RemnantID, rr.RemnantReasoning, 0,
		rr.RemnantText, rr.RemnantImages, rr.RemnantCalls, nil, usageEvent); err != nil {
		return nil, err
	}
	if err := addCustom(discardName, map[string]any{"message_id": rr.RemnantID, "preserved": true}); err != nil {
		return nil, err
	}
	if err := appendRemnantMessage(&out, imageName, rr.KeepID, rr.KeepReasoning, rr.KeepReasoningMs,
		rr.KeepText, rr.KeepImages, rr.KeepCalls, rr.KeepUsage, usageEvent); err != nil {
		return nil, err
	}
	return out, nil
}

func appendRemnantMessage(out *[]Event, imageName, msgID, reasoning string, reasoningMs int64, text string,
	images []RemnantImage, calls []RemnantCall, usage *Usage,
	usageEvent func(msgID string, u Usage) (Event, error)) error {
	if reasoning != "" {
		rid := msgID + ":reasoning"
		*out = append(*out,
			NewReasoningStart(msgID),
			NewReasoningMessageStart(rid),
			NewReasoningMessageContent(rid, reasoning),
			NewReasoningMessageEnd(rid),
			NewReasoningEnd(msgID),
		)
	}
	if reasoningMs > 0 {
		ev, err := NewCustom(ReasoningDurationName, ReasoningDuration{MessageID: msgID, DurationMS: reasoningMs})
		if err != nil {
			return err
		}
		*out = append(*out, ev)
	}
	if text != "" {
		*out = append(*out,
			NewTextMessageStart(msgID),
			NewTextMessageContent(msgID, text),
			NewTextMessageEnd(msgID),
		)
	}
	for _, img := range images {
		if img.URL == "" {
			continue
		}
		ev, err := NewCustom(imageName, map[string]any{
			"messageId": msgID, "mime_type": img.MIMEType, "url": img.URL,
		})
		if err != nil {
			return err
		}
		*out = append(*out, ev)
	}
	for _, c := range calls {
		start := NewToolCallStart(c.ID, c.Name, msgID)
		start.ContentAt, start.PreviousContentAt = c.ContentAt, c.PreviousContentAt
		*out = append(*out, start)
		if c.Args != "" {
			*out = append(*out, NewToolCallArgs(c.ID, c.Args))
		}
		*out = append(*out, NewToolCallEnd(c.ID))
	}
	if usage != nil && usageEvent != nil {
		ev, err := usageEvent(msgID, *usage)
		if err != nil {
			return err
		}
		*out = append(*out, ev)
	}
	return nil
}
