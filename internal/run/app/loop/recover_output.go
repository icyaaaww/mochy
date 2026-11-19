package loop

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/agui"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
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
				var ev agui.Event
				if err := json.Unmarshal(c.Payload, &ev); err != nil {
					return nil, err
				}
				if err := p.apply(ev); err != nil {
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
		Incomplete: true, Superseded: true, Usage: p.usage, ReasoningMs: p.reasoningMs, Timing: p.timing}, nil
}

type partialOutput struct {
	id              kernel.NodeID
	text, reasoning string
	calls           []wire.ToolCall
	images          wire.Parts
	usage           *wire.TokenUsage
	reasoningMs     int64
	timing          wire.ContentTiming
}

func (p *partialOutput) open(id string) {
	if id != string(p.id) {
		*p = partialOutput{id: kernel.NodeID(id)}
	}
}

func (p *partialOutput) apply(e agui.Event) error {
	switch e.Type {
	case agui.TextMessageStart, agui.ReasoningStart:
		p.open(e.MessageID)
	case agui.TextMessageContent:
		p.open(e.MessageID)
		p.text += e.Delta
	case agui.ReasoningMessageContent:
		p.reasoning += e.Delta
	case agui.ToolCallStart:
		p.open(e.ParentID)
		p.calls = append(p.calls, wire.ToolCall{CallID: e.ToolCallID, Name: e.ToolName})
	case agui.ToolCallArgs:
		for i := range p.calls {
			if p.calls[i].CallID == e.ToolCallID {
				p.calls[i].Args += e.Delta
				break
			}
		}
	case agui.Custom:
		switch e.Name {
		case agui.RoundResetName:
			*p = partialOutput{}
		case agui.MessageUsageName:
			var u agui.MessageUsage
			if err := json.Unmarshal(e.Value, &u); err != nil {
				return err
			}
			if u.MessageID == string(p.id) {
				p.usage = new(wire.TokenUsage(u.Usage))
			}
		case agui.ReasoningDurationName:
			var d agui.ReasoningDuration
			if err := json.Unmarshal(e.Value, &d); err != nil {
				return err
			}
			if d.MessageID == string(p.id) {
				p.reasoningMs = d.DurationMS
			}
		case ImageContentName:
			var image ImageContent
			if err := json.Unmarshal(e.Value, &image); err != nil {
				return err
			}
			p.open(image.MessageID)
			key, ok := msg.BlobKey(image.URL)
			if !ok {
				return fmt.Errorf("recover output: image has no blob reference")
			}
			p.images = append(p.images, wire.Image{Key: key, Mime: image.MIMEType})
		}
	}
	recordContent(&p.timing, e)
	return nil
}
