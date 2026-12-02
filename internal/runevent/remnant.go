package runevent

// SignRemnantImages is SignImages for the images of a RoundRemnant
// snapshot: each stored image gives way to its ExitImage, an image whose
// key does not sign keeping its identity without a url. An image of an
// older snapshot keeps its url, and one with neither is left out.
func SignRemnantImages(in []RemnantImage, sign func(string) (string, error)) []RemnantImage {
	var out []RemnantImage
	for _, img := range in {
		switch {
		case img.Key != "":
			out = append(out, RemnantImage{ShownImage: ShownImage{MIMEType: img.MIMEType}, ExitImage: img.exit(sign)})
		case img.URL != "":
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
		if img.URL == "" && img.Ref == "" {
			continue
		}
		ev, err := NewCustom(imageName, struct {
			MessageID string `json:"messageId"`
			MIMEType  string `json:"mime_type"`
			ExitImage
		}{msgID, img.MIMEType, img.ExitImage})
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
