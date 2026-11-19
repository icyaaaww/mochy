package app

import (
	"github.com/cloudwego/eino/schema"

	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// MergeUsage folds one stream frame's usage report into the call's. Frames
// are snapshots, not deltas, and upstreams do not keep them consistent: a
// later report may revise the prompt side (relays open with an estimate
// and send the real split, cache reads included, at the end). So the
// prompt side is taken whole, with the total, from the latest frame that
// reports a prompt; a per-field maximum could pair one report's input with
// another's cache split. Output counts only grow. The total is at least
// prompt plus output and is kept when an upstream reports more.
func MergeUsage(dst, src *schema.TokenUsage) {
	if src == nil {
		return
	}
	if src.PromptTokens > 0 {
		dst.PromptTokens = src.PromptTokens
		dst.PromptTokenDetails = src.PromptTokenDetails
		dst.TotalTokens = src.TotalTokens
	}
	dst.CompletionTokens = max(dst.CompletionTokens, src.CompletionTokens)
	dst.CompletionTokensDetails.ReasoningTokens = max(dst.CompletionTokensDetails.ReasoningTokens,
		src.CompletionTokensDetails.ReasoningTokens)
	dst.TotalTokens = max(dst.TotalTokens, dst.PromptTokens+dst.CompletionTokens)
}

// billable is u with the output a provider bills: reasoning included,
// counted once, so totals, costs and charges match the bill. Most
// upstreams count reasoning inside the output and report it again as a
// part of it; some (xAI's Chat Completions, relays that pass a native
// split through) report it beside the output, and their total then holds
// it on top of prompt plus output. Reasoning above the output, or a total
// that leaves room for it beyond prompt plus output, is the second kind,
// and is added to the output. A Chat Completions channel may front any
// upstream, so the numbers decide, not the format.
func billable(u schema.TokenUsage) schema.TokenUsage {
	p, c, r := u.PromptTokens, u.CompletionTokens, u.CompletionTokensDetails.ReasoningTokens
	if r > 0 && (r > c || u.TotalTokens >= p+c+r) {
		u.CompletionTokens = c + r
	}
	u.TotalTokens = max(u.TotalTokens, p+u.CompletionTokens)
	return u
}

// withoutUsage is m with its usage report removed. Forwarded frames carry
// none: eino's ConcatMessages takes each field's maximum, so the merged
// value travels alone on the stream's last frame. m is upstream's and is
// not modified.
func withoutUsage(m *schema.Message) *schema.Message {
	if m == nil || m.ResponseMeta == nil || m.ResponseMeta.Usage == nil {
		return m
	}
	c, rm := *m, *m.ResponseMeta
	rm.Usage = nil
	c.ResponseMeta = &rm
	return &c
}

// billed is m with its usage report made billable; m is upstream's and
// is not modified.
func billed(m *schema.Message) *schema.Message {
	if m == nil || m.ResponseMeta == nil || m.ResponseMeta.Usage == nil {
		return m
	}
	c, rm := *m, *m.ResponseMeta
	u := billable(*rm.Usage)
	rm.Usage = &u
	c.ResponseMeta = &rm
	return &c
}

// usageFrame is the stream's last frame: the merged usage, nothing else.
func usageFrame(u schema.TokenUsage) *schema.Message {
	return &schema.Message{Role: schema.Assistant, ResponseMeta: &schema.ResponseMeta{Usage: &u}}
}

// usageFrom is the one mapping of eino's token report to usage's counts;
// Known is left to the caller, who knows how the call ended.
func usageFrom(u *schema.TokenUsage) usagedomain.TokenUsage {
	if u == nil {
		return usagedomain.TokenUsage{}
	}
	return usagedomain.TokenUsage{Input: int64(u.PromptTokens), CachedInput: int64(u.PromptTokenDetails.CachedTokens),
		CacheWrite: int64(u.PromptTokenDetails.CacheWriteTokens), Output: int64(u.CompletionTokens),
		Reasoning: int64(u.CompletionTokensDetails.ReasoningTokens)}
}

// partialUsage maps the tokens a stream reported before failing or closing;
// without any usage frame u is zero and so is the result (Known false).
func partialUsage(u schema.TokenUsage) usagedomain.TokenUsage {
	if u == (schema.TokenUsage{}) {
		return usagedomain.TokenUsage{}
	}
	bu := billable(u)
	return usageFrom(&bu)
}
