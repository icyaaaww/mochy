package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/runevent"
)

// recoverStream reads only the durable tail of the old generation. The
// caller holds the new writer fence; no old writer can extend that tail.
func recoverStream(ctx context.Context, log execapp.StreamLog, w Write, r Resume) (*wire.Node, error) {
	h, err := log.Head(ctx, w.Exec)
	if err != nil || h.Tail == 0 || h.Gen == w.Ref.Lease.Gen {
		return nil, err
	}
	from := h.LastRound.Seq
	if from == 0 {
		from = h.GenStarts[len(h.GenStarts)-1].Seq
	}
	var p partialOutput
	for from <= h.Tail {
		cs, err := log.ReadRange(ctx, w.Exec, from, int(min(256, h.Tail-from+1)))
		if err != nil {
			return nil, err
		}
		if len(cs) == 0 {
			return nil, fmt.Errorf("recover output: missing stream tail at %d", from)
		}
		for _, c := range cs {
			if c.Gen == h.Gen && c.Kind == execdomain.ChunkData {
				var ev runevent.Event
				if err := json.Unmarshal(c.Payload, &ev); err != nil {
					return nil, err
				}
				if err := p.apply(ctx, ev); err != nil {
					return nil, err
				}
			}
			from = c.Seq + 1
		}
	}
	if p.id == "" || p.id == r.After {
		return nil, nil
	}
	parts := wire.Parts{}
	if p.reasoning != "" {
		parts = append(parts, wire.Reasoning{Text: p.reasoning})
	}
	if p.text != "" {
		parts = append(parts, wire.Text{Text: p.text})
	}
	for _, c := range p.calls {
		parts = append(parts, c)
	}
	parts = append(parts, p.images...)
	if len(parts) == 0 {
		return nil, nil
	}
	origin := r.By
	origin.Run = w.Ref.Run
	return &wire.Node{ID: p.id, Role: wire.RoleAssistant, Origin: origin, Parts: parts,
		Incomplete: true, Superseded: true, Usage: p.usage, ReasoningMs: p.reasoningMs, Timing: p.timing, Display: p.display}, nil
}

type partialOutput struct {
	id              kernel.NodeID
	text, reasoning string
	calls           []wire.ToolCall
	images          wire.Parts
	usage           *wire.TokenUsage
	reasoningMs     int64
	timing          wire.ContentTiming
	display         json.RawMessage
}

func (p *partialOutput) open(id string) {
	if id != string(p.id) {
		*p = partialOutput{id: kernel.NodeID(id)}
	}
}

func (p *partialOutput) apply(ctx context.Context, e runevent.Event) error {
	switch e.Type {
	case runevent.TextMessageStart, runevent.ReasoningStart:
		p.open(e.MessageID)
	case runevent.TextMessageContent:
		p.open(e.MessageID)
		p.text += e.Delta
	case runevent.ReasoningMessageContent:
		p.reasoning += e.Delta
	case runevent.ToolCallStart:
		p.open(e.ParentID)
		p.calls = append(p.calls, wire.ToolCall{CallID: e.ToolCallID, Name: e.ToolName})
	case runevent.ToolCallArgs:
		for i := range p.calls {
			if p.calls[i].CallID == e.ToolCallID {
				p.calls[i].Args += e.Delta
				break
			}
		}
	case runevent.Custom:
		switch e.Name {
		case runevent.RoundResetName:
			*p = partialOutput{}
		case runevent.MessageUsageName:
			var u runevent.MessageUsage
			if err := json.Unmarshal(e.Value, &u); err != nil {
				return err
			}
			if u.MessageID == string(p.id) {
				p.usage = new(wire.TokenUsage(u.Usage))
			}
		case runevent.ReasoningDurationName:
			var d runevent.ReasoningDuration
			if err := json.Unmarshal(e.Value, &d); err != nil {
				return err
			}
			if d.MessageID == string(p.id) {
				p.reasoningMs = d.DurationMS
			}
		case runevent.ImageContentName:
			var image runevent.ImageContent
			if err := json.Unmarshal(e.Value, &image); err != nil {
				return err
			}
			if image.Key == "" {
				slog.WarnContext(ctx, "recover output: skipping legacy image_content without blob key", "message_id", image.MessageID)
				return nil
			}
			p.open(image.MessageID)
			p.images = append(p.images, wire.Image{Key: image.Key, Mime: image.MIMEType, SourceRef: image.Source})
		case runevent.MessageDisplayName:
			var md runevent.MessageDisplay
			if err := json.Unmarshal(e.Value, &md); err != nil {
				return err
			}
			if md.MessageID != "" {
				p.open(md.MessageID)
			}
			if len(md.ImageGen) > 0 && string(md.ImageGen) != "null" {
				raw, err := json.Marshal(map[string]json.RawMessage{"image_gen": md.ImageGen})
				if err != nil {
					return err
				}
				p.display = raw
			}
		}
	}
	recordContent(&p.timing, e)
	return nil
}
