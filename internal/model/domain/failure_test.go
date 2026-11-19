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
		{"403", 403, "", "", false, FailAuth},
		{"429", 429, "", "", false, FailRateLimited},
		{"429 retry-after", 429, "3", "", false, FailRateLimited},
		{"500", 500, "", "", false, FailUnavailable},
		{"503", 503, "", "", false, FailUnavailable},
		{"529", 529, "", "", false, FailUnavailable},
		{"400", 400, "", `{"error":"bad"}`, false, FailBadRequest},
		{"404", 404, "", "", false, FailBadRequest},
		{"2xx broke", 200, "", "", false, FailInterrupted},
		{"body overflow beats 400", 400, "", `{"error":{"code":"context_length_exceeded"}}`, false, FailContextOverflow},
		{"body quota beats 429", 429, "", `{"error":{"code":"insufficient_quota"}}`, false, FailQuota},
		{"body filter", 400, "", `{"error":{"code":"content_filter"}}`, false, FailContentFiltered},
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
