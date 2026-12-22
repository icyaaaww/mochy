package app

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/cloudwego/eino/adk"
	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// InternalMaxIterations bounds an internal agent run's model rounds so
// background maintenance cannot loop forever.
const InternalMaxIterations = 200

// ADKMaxIterations maps a round limit (where <= 0 means unbounded) to eino
// ADK's ChatModelAgentConfig.MaxIterations, which treats <= 0 as a silent 20-round
// default.
func ADKMaxIterations(limit int) int {
	if limit <= 0 {
		return math.MaxInt
	}
	return limit
}

// InternalRun is a model run outside any conversation: the system's own
// work on an owner's behalf, with exactly the instruction, tools and
// request parameters it is given. It inherits no preset, persona, memory,
// skills, question tool, delegation or background tools. Spec.Purpose
// names it in usage; Spec.Lease fences its usage rows.
type InternalRun struct {
	Spec        CallSpec
	Name        string
	Instruction string
	Tools       []einotool.BaseTool
	// Direct makes one model call instead of an agent loop; it takes no
	// tools.
	Direct bool
}

// ErrDirectWithTools is a direct internal call given tools.
var ErrDirectWithTools = errors.New("model: a direct internal call takes no tools")

// RunInternal runs r on the owner's model route, with the candidate order,
// retries, failover and usage of a run's call, and returns the reply
// messages. When it returns, no tool of the run is still executing.
func (rt *Router) RunInternal(ctx context.Context, messages []*schema.Message, r InternalRun) ([]*schema.Message, error) {
	if r.Direct && len(r.Tools) > 0 {
		return nil, ErrDirectWithTools
	}
	b, err := rt.Bind(ctx, r.Spec)
	if err != nil {
		return nil, fmt.Errorf("bind model: %w", err)
	}
	if b.Release != nil {
		defer b.Release()
	}
	limit := InternalMaxIterations
	if r.Direct {
		limit = 1
	}
	cfg := &adk.ChatModelAgentConfig{Name: r.Name, Description: r.Name, Instruction: r.Instruction, Model: b.Model,
		ModelFailoverConfig: b.Failover, MaxIterations: ADKMaxIterations(limit)}
	if !r.Direct {
		cfg.ToolsConfig.Tools = r.Tools
	}
	ag, err := adk.NewChatModelAgent(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("build internal agent: %w", err)
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	it := adk.NewRunner(run, adk.RunnerConfig{Agent: ag}).Run(run, messages)
	var out []*schema.Message
	var failed error
	for {
		ev, ok := it.Next()
		if !ok {
			break
		}
		if failed != nil {
			continue // drain: the producer exits only once its tools have
		}
		if ev.Err != nil {
			failed = ev.Err
			cancel()
			continue
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil {
			continue
		}
		m, err := ev.Output.MessageOutput.GetMessage()
		var again *adk.WillRetryError
		if errors.As(err, &again) {
			continue
		}
		if err != nil {
			failed = err
			cancel()
			continue
		}
		out = append(out, m)
	}
	if failed != nil {
		return nil, failed
	}
	if len(out) == 0 {
		return nil, errors.New("model: internal run returned no reply")
	}
	return out, nil
}
