package loop

import (
	"context"
	"errors"
	"fmt"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// runAgent builds a fresh ChatModelAgent over plan's compiled CAS tool
// declarations and committed history, running without a checkpoint store:
// history is the only checkpoint.
func (a *attempt) runAgent(ctx context.Context, plan *domain.CompiledPlan) error {
	b, err := a.d.p.Models.Bind(ctx, a.callSpec(PurposeRun))
	if err != nil {
		return fmt.Errorf("bind model: %w", err)
	}
	if b.Release != nil {
		defer b.Release()
	}
	tools, err := compiledTools(plan.Tools)
	if err != nil {
		return fmt.Errorf("compile tools: %w", err)
	}
	a.mu.Lock()
	msgs, _, err := a.materialize(plan, b.LinksImages)
	rem, bounded := a.view.RemainingRounds()
	a.mu.Unlock()
	if err != nil {
		return err
	}
	maxIter := modelapp.ADKMaxIterations(0)
	if bounded {
		maxIter = modelapp.ADKMaxIterations(max(rem, 1))
	}
	declared := make(map[string]bool, len(plan.Tools))
	for _, snap := range plan.Tools {
		declared[snap.Name] = true
	}
	cfg := &adk.ChatModelAgentConfig{
		Name:                "loop",
		Description:         "one attempt of a run",
		Model:               b.Model,
		ModelFailoverConfig: b.Failover,
		MaxIterations:       maxIter,
		Handlers: []adk.ChatModelAgentMiddleware{&loop{
			a:              a,
			initial:        plan,
			linksImages:    b.LinksImages,
			toolsHash:      plan.ToolsHash,
			declared:       declared,
			takeSalvage:    b.TakeSalvage,
			takeRouteClear: b.TakeRouteClear,
		}},
	}
	cfg.ToolsConfig.Tools = tools
	// A call to a tool not declared in plan.Tools stays open here; the next
	// boundary dispatches it and records TextUnknownTool for it.
	cfg.ToolsConfig.UnknownToolsHandler = func(context.Context, string, string) (string, error) {
		return TextUnknownTool, nil
	}
	ag, err := adk.NewChatModelAgent(ctx, cfg)
	if err != nil {
		return fmt.Errorf("build agent: %w", err)
	}
	it := adk.NewRunner(ctx, adk.RunnerConfig{Agent: ag, EnableStreaming: true}).Run(ctx, msgs)
	var last error
	for {
		ev, ok := it.Next()
		if !ok {
			if last != nil && b.TakeSalvage != nil {
				if sv := b.TakeSalvage(); sv != nil {
					fb, cerr := a.commitSalvaged(ctx, sv, nil)
					if cerr != nil {
						return cerr
					}
					if fb != nil {
						a.Switched(*fb)
					}
					return nil
				}
			}
			return last
		}
		if ev.Err != nil {
			last = ev.Err
		}
		if ev.Output != nil && ev.Output.MessageOutput != nil {
			drain(ev.Output.MessageOutput.MessageStream)
		}
	}
}

// callSpec is a model call of the attempt for purpose: the run's model,
// lineage and lease, its retries and switches announced on the stream.
func (a *attempt) callSpec(purpose string) modelapp.CallSpec {
	pullHint := ""
	if purpose != PurposeCompaction && !a.isPureImage() && a.hasCloudPull() {
		pullHint = fmt.Sprintf("use %s with the attachment:/ URI above to inspect or crop the lossless original", toolsdomain.ToolCopy)
	}
	return modelapp.CallSpec{Owner: a.spec.Owner, Tree: a.spec.Tree, Branch: a.spec.Branch,
		Run: a.spec.Run, Root: a.spec.RootRun, Parent: a.spec.ParentRun, RunExec: a.spec.Exec, Lease: a.spec.Lease,
		Admit: a.spec.AdmitKey, Purpose: purpose, Model: modeldomain.ModelID(a.spec.Config.Model),
		Thinking: a.spec.Config.Thinking, AllowSalvage: purpose == PurposeRun, ImageParams: a.spec.Config.ImageParams,
		AttachmentPullHint: pullHint, SuppressImageNotes: purpose == PurposeCompaction, Notices: a}
}

func drain(s *schema.StreamReader[*schema.Message]) {
	if s == nil {
		return
	}
	defer s.Close()
	for {
		if _, err := s.Recv(); err != nil {
			return
		}
	}
}

// isModelFailure reports a model error the model context gave up on.
func isModelFailure(err error) (ModelFailure, bool) {
	var mf ModelFailure
	if errors.As(err, &mf) {
		return mf, true
	}
	return nil, false
}

// Retried sends run_retry for model's retry of a request on its channel;
// the model calls it outside mu.
func (a *attempt) Retried(r modelapp.Retry) {
	a.notice(RunRetryName, RetryNotice{Reason: r.Reason, Phase: r.Phase, Attempt: r.Attempt, MaxRetries: r.MaxRetries,
		Switchable: r.Switchable, Channel: r.Channel.Name, ProviderID: r.Channel.Key, Error: errorText(r.Err),
		DelayMs: r.Delay.Milliseconds()})
}

// Switched sends provider_fallback for model's move to another channel;
// the model calls it outside mu.
func (a *attempt) Switched(f modelapp.Fallback) {
	a.notice(ProviderFallbackName, FallbackNotice{FromProviderID: f.From.Key, FromProviderName: f.From.Name,
		FromModel: f.From.Upstream, ToProviderID: f.To.Key, ToProviderName: f.To.Name, ToModel: f.To.Upstream,
		Reason: string(f.Reason), Attempt: f.Attempt, Error: errorText(f.Err)})
}

func (a *attempt) notice(name string, v any) {
	ev, err := runevent.NewCustom(name, v)
	if err != nil {
		a.d.log.Warn("notice not encodable; not sent", "name", name, "run", a.spec.Run, "err", err)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.emit(ev)
}

// errorText is a model failure's text as the run would end with it, so a
// retry, a switch, the stop and the run's error read alike; "" for none.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	if mf, ok := isModelFailure(err); ok {
		return domain.FailureText(mf.FailureKind(), "", causeText(err))
	}
	return causeText(err)
}
