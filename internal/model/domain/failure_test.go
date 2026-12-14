package domain

import "testing"

func TestClassifyHTTP(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		retry   string
		body    string
		notSent bool
		want    FailureClass
	}{
		{"not sent", 500, "", "", true, FailInterrupted},
		{"no head", 0, "", "", false, FailInterrupted},
		{"401", 401, "", "", false, FailAuth},
		{"402", 402, "", "", false, FailQuota},
		{"403", 403, "", "", false, FailAuth},
		{"408 timeout", 408, "", `{"error":"request timeout"}`, false, FailUnavailable},
		{"429", 429, "", "", false, FailRateLimited},
		{"429 retry-after", 429, "3", "", false, FailRateLimited},
		{"429 monthly cap exceeded", 429, "", `{"error":{"message":"Your project has exceeded its monthly spending cap.","status":"RESOURCE_EXHAUSTED"}}`, false, FailQuota},
		{"429 temporary limit before monthly cap", 429, "", `{"error":{"message":"Your project is temporarily rate-limited to prevent exceeding its monthly spending cap.","status":"RESOURCE_EXHAUSTED"}}`, false, FailRateLimited},
		{"429 per-minute quota stays rate limited", 429, "", `{"error":{"message":"Quota exceeded for quota metric 'requests' and limit 'Requests per minute'"}}`, false, FailRateLimited},
		{"429 quota_exceeded code stays rate limited", 429, "", `{"error":{"code":"quota_exceeded","message":"too many requests per minute"}}`, false, FailRateLimited},
		{"500", 500, "", "", false, FailUnavailable},
		{"503", 503, "", "", false, FailUnavailable},
		{"529", 529, "", "", false, FailUnavailable},
		{"400", 400, "", `{"error":"bad"}`, false, FailBadRequest},
		{"404", 404, "", "", false, FailBadRequest},
		{"2xx broke", 200, "", "", false, FailInterrupted},
		{"body overflow beats 400", 400, "", `{"error":{"code":"context_length_exceeded"}}`, false, FailContextOverflow},
		{"body quota beats 429", 429, "", `{"error":{"code":"insufficient_quota"}}`, false, FailQuota},
		{"body insufficient_balance", 400, "", `{"error":{"code":"insufficient_balance"}}`, false, FailQuota},
		{"body insufficient_credits", 403, "", `{"error":{"code":"insufficient_credits"}}`, false, FailQuota},
		{"body insufficient credits phrase", 400, "", `{"error":{"message":"Insufficient credits on account"}}`, false, FailQuota},
		{"body insufficient_user_quota", 403, "", `{"error":{"code":"insufficient_user_quota"}}`, false, FailQuota},
		{"body chinese balance exhausted", 403, "", `{"error":{"message":"账户余额不足，请充值"}}`, false, FailQuota},
		{"body filter", 400, "", `{"error":{"code":"content_filter"}}`, false, FailContentFiltered},
		{"400 overloaded stays transient", 400, "", `{"error":{"message":"model is currently overloaded"}}`, false, FailUnavailable},
		{"400 service unavailable stays transient", 400, "", `{"error":{"message":"Service Unavailable"}}`, false, FailUnavailable},
		{"400 temporarily unavailable stays transient", 400, "", `{"error":{"message":"Temporarily Unavailable"}}`, false, FailUnavailable},
		{"400 server is busy stays transient", 400, "", `{"error":{"message":"Server is busy, please try again later"}}`, false, FailUnavailable},
		{"400 system is busy stays transient", 400, "", `{"error":{"message":"System is busy"}}`, false, FailUnavailable},
		{"400 too busy stays transient", 400, "", `{"error":{"message":"backend too busy"}}`, false, FailUnavailable},
		{"400 model is busy stays transient", 400, "", `{"error":{"message":"Model is busy right now"}}`, false, FailUnavailable},
		{"400 too many requests stays transient", 400, "", `{"error":{"message":"Too Many Requests"}}`, false, FailRateLimited},
		{"400 rate limit stays transient", 400, "", `{"error":{"message":"Rate limit reached"}}`, false, FailRateLimited},
		{"anthropic overloaded", 529, "", `{"type":"error","error":{"type":"overloaded_error"}}`, false, FailUnavailable},
		{"gemini exhausted", 429, "", `{"error":{"status":"RESOURCE_EXHAUSTED"}}`, false, FailRateLimited},
		{"prompt too long", 400, "", `prompt is too long: 300000 tokens`, false, FailContextOverflow},
		{"anthropic window full", 400, "", "input length and `max_tokens` exceed context limit: 196500 + 128000 > 200000", false, FailContextOverflow},
		{"gemini too many tokens", 400, "", `{"error":{"code":400,"message":"The input token count (1200000) exceeds the maximum number of tokens allowed (1048576).","status":"INVALID_ARGUMENT"}}`, false, FailContextOverflow},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ClassifyHTTP(c.status, c.retry, []byte(c.body), c.notSent); got != c.want {
				t.Fatalf("ClassifyHTTP = %q, want %q", got, c.want)
			}
		})
	}
}
