package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// ProgressEvent is the CUSTOM event name of a tool's progress.
const ProgressEvent = "tool_progress"

// OutputEvent is the CUSTOM event name of a chunk of a background tool's
// output; its value is the chunk as a JSON string.
const OutputEvent = "tool_output"

// ErrBadProgress: a progress value that does not encode as an event.
var ErrBadProgress = errors.New("execution: bad tool progress")

// ToolExecs is the stream of tool executions on s: what a tool call writes
// while it runs and what a background call's next attempt opens.
type ToolExecs struct{ s *Service }

func NewToolExecs(s *Service) ToolExecs { return ToolExecs{s: s} }

// Emitter writes progress to the attempt open under lease. It drops
// output: a foreground call's result carries it, and a background attempt
// reads it again from the start.
func (t ToolExecs) Emitter(lease kernel.LeaseRef, _ kernel.ExecID) toolrt.Emitter {
	return emitter{s: t.s, lease: lease}
}

// OpenAttempt opens the next gen of exec's stream under lease. A gen this
// process already holds open is reused.
func (t ToolExecs) OpenAttempt(ctx context.Context, exec kernel.ExecID, lease kernel.LeaseRef) (toolrt.Emitter, error) {
	if _, ok := t.s.Live(lease); !ok {
		if _, err := t.s.OpenToolStream(ctx, exec, lease); err != nil {
			return nil, err
		}
	}
	return emitter{s: t.s, lease: lease, output: true}, nil
}

type emitter struct {
	s      *Service
	lease  kernel.LeaseRef
	output bool
}

func (e emitter) Progress(_ kernel.ExecID, p tool.Progress) error {
	return e.custom(ProgressEvent, p)
}

func (e emitter) Output(_ kernel.ExecID, data []byte) error {
	if !e.output {
		return nil
	}
	return e.custom(OutputEvent, string(data))
}

func (e emitter) custom(name string, v any) error {
	ev, err := runevent.NewCustom(name, v)
	if err != nil {
		return errors.Join(ErrBadProgress, err)
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return errors.Join(ErrBadProgress, err)
	}
	_, err = e.s.EmitEvent(e.lease, b)
	return err
}
