package domain

import "strings"

// FailureClass is why one model call attempt failed.
type FailureClass string

const (
	FailAuth            FailureClass = "auth"
	FailRateLimited     FailureClass = "rate_limited"
	FailQuota           FailureClass = "quota"
	FailUnavailable     FailureClass = "unavailable"
	FailBadRequest      FailureClass = "bad_request"
	FailContextOverflow FailureClass = "context_overflow"
	FailContentFiltered FailureClass = "content_filtered"
	FailCanceled        FailureClass = "canceled"
	FailInterrupted     FailureClass = "interrupted"
)

// refusal reports whether c is an upstream refusal that rarely recovers with
// extended retries (capped at FastRetries silent attempts).
func (c FailureClass) refusal() bool {
	switch c {
	case FailAuth, FailQuota, FailBadRequest, FailContentFiltered:
		return true
	}
	return false
}

// Body error codes and messages, checked before the status. Earlier rows win.
var bodyRules = []struct {
	class FailureClass
	marks []string
}{
	{FailContextOverflow, []string{"context_length_exceeded", "context window is full", "exceeds the context window",
		"maximum context length is", "input token limit is", "range of input length should be",
		"prompt is too long", "input_too_large", "input token count exceeds the maximum", "exceeds the maximum number of tokens allowed",
		"exceed context limit"}},
	{FailContentFiltered, []string{"content_filter", "content_policy_violation", "data_inspection_failed"}},
	{FailQuota, []string{"insufficient_quota", "insufficient balance", "insufficient_balance",
		"insufficient_credits", "insufficient credits", "insufficient_user_quota", "余额不足",
		"billing_hard_limit_reached", "credit balance is too low", "exceeded its monthly spending cap"}},
	{FailAuth, []string{"invalid_api_key", "authentication_error", "permission_error", "api_key_invalid",
		"permission_denied"}},
	{FailRateLimited, []string{"rate_limit_exceeded", "rate_limit_error", "resource_exhausted",
		"too many requests", "rate limit"}},
	{FailUnavailable, []string{"overloaded", "server_error", "\"unavailable\"",
		"service unavailable", "temporarily unavailable",
		"server is busy", "system is busy", "too busy", "model is busy"}},
}

// ClassifyHTTP classifies a failed attempt from what the transport saw.
// body is the error body, or for a 2xx head the error its stream broke
// with. notSent or status 0 (no response head) is Interrupted. Otherwise
// body codes win over the status: 401/403 Auth, 402 Quota, 408 Unavailable,
// 429 RateLimited, 5xx and 529 Unavailable, other statuses BadRequest.
// retryAfter does not change the class: a 429 is RateLimited with or without it.
func ClassifyHTTP(status int, retryAfter string, body []byte, notSent bool) FailureClass {
	return ClassifyHTTPFor(status, retryAfter, body, notSent, false)
}

// ClassifyHTTPFor classifies a failed HTTP attempt like ClassifyHTTP, but when
// nonIdempotent is true and the request was sent, 5xx and broken-2xx responses
// classify by status before inspecting body rules so gateway/upstream 502/504
// bodies mentioning quota or rate limits cannot trigger a double-billed retry.
func ClassifyHTTPFor(status int, retryAfter string, body []byte, notSent, nonIdempotent bool) FailureClass {
	if notSent || status == 0 {
		return FailInterrupted
	}
	if nonIdempotent {
		switch {
		case status >= 500:
			return FailUnavailable
		case status >= 200 && status < 300:
			return FailInterrupted
		}
	}
	b := strings.ToLower(string(body))
	for _, r := range bodyRules {
		for _, m := range r.marks {
			if strings.Contains(b, m) {
				return r.class
			}
		}
	}
	switch {
	case status == 401 || status == 403:
		return FailAuth
	case status == 402:
		return FailQuota
	case status == 408:
		return FailUnavailable
	case status == 429:
		return FailRateLimited
	case status >= 500:
		return FailUnavailable
	case status >= 200 && status < 300:
		// The head was 2xx and the stream then broke.
		return FailInterrupted
	}
	return FailBadRequest
}
