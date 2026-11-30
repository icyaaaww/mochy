package protocol_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// What a client leaves in the Observation is enough for ClassifyHTTP,
// which is how model/app classifies a failed attempt.
func TestFailureClassification(t *testing.T) {
	tests := []struct {
		name       string
		reply      fakeoai.Reply
		stream     bool
		want       domain.FailureClass
		status     int
		retryAfter string
	}{
		{"auth", fakeoai.Fail(401, "Incorrect API key provided"), false, domain.FailAuth, 401, ""},
		{"rate limited", fakeoai.RateLimited("7"), false, domain.FailRateLimited, 429, "7"},
		{"rate limited stream", fakeoai.RateLimited("3"), true, domain.FailRateLimited, 429, "3"},
		{"unavailable", fakeoai.Fail(503, "overloaded"), true, domain.FailUnavailable, 503, ""},
		{"context overflow", fakeoai.Fail(400, "This model's maximum context length is 8192 tokens"), false,
			domain.FailContextOverflow, 400, ""},
		{"bad request", fakeoai.Fail(400, "messages: invalid"), false, domain.FailBadRequest, 400, ""},
		{"cut mid stream", fakeoai.Reply{Content: []string{"a", "b", "c"}, CutAfter: 1}, true,
			domain.FailInterrupted, 200, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := fakeoai.New(t, tt.reply)
			a := newAttempt(t, srv, newUpstream(srv), app.ModelConfig{})
			var err error
			if tt.stream {
				sr, serr := a.client.Stream(context.Background(), history())
				if err = serr; err == nil {
					_, err = concat(sr)
				}
			} else {
				_, err = a.client.Generate(context.Background(), history())
			}
			if err == nil {
				t.Fatal("call succeeded")
			}
			o := a.obs
			got := domain.ClassifyHTTP(o.Status, o.RetryAfter, o.ErrBody, !o.Sent)
			if got != tt.want || o.Status != tt.status || o.RetryAfter != tt.retryAfter || !o.Sent {
				t.Fatalf("class %s status %d retry %q sent %v (err %v), want %s %d %q",
					got, o.Status, o.RetryAfter, o.Sent, err, tt.want, tt.status, tt.retryAfter)
			}
			if n := len(srv.Requests()); n != 1 {
				t.Fatalf("SDK sent %d requests; it must not retry", n)
			}
		})
	}
}

// The native formats classify the same way, and their SDKs do not retry:
// a retry would be a second round trip of the one egress binding. The
// overflow bodies are what the vendors send; an overflow is the existing
// context-overflow failure.
func TestNativeFailureClassification(t *testing.T) {
	tests := []struct {
		name   string
		format domain.Format
		reply  wireReply
		want   domain.FailureClass
	}{
		{"anthropic rate limited", domain.FormatAnthropic, wireReply{Status: 429, Type: "application/json",
			Body: `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`}, domain.FailRateLimited},
		{"anthropic overloaded", domain.FormatAnthropic, wireReply{Status: 529, Type: "application/json",
			Body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`}, domain.FailUnavailable},
		{"anthropic unavailable", domain.FormatAnthropic, wireReply{Status: 503, Type: "text/plain", Body: "upstream down"},
			domain.FailUnavailable},
		{"anthropic prompt too long", domain.FormatAnthropic, wireReply{Status: 400, Type: "application/json",
			Body: `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`},
			domain.FailContextOverflow},
		{"anthropic window full", domain.FormatAnthropic, claudeLimit(199000), domain.FailContextOverflow},
		{"google exhausted", domain.FormatGoogle, wireReply{Status: 429, Type: "application/json",
			Body: `{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`},
			domain.FailRateLimited},
		{"google unavailable", domain.FormatGoogle, wireReply{Status: 503, Type: "application/json",
			Body: `{"error":{"code":503,"message":"The model is overloaded. Please try again later.","status":"UNAVAILABLE"}}`},
			domain.FailUnavailable},
		{"google too many tokens", domain.FormatGoogle, wireReply{Status: 400, Type: "application/json",
			Body: `{"error":{"code":400,"message":"The input token count (1200000) exceeds the maximum number of tokens allowed (1048576).","status":"INVALID_ARGUMENT"}}`},
			domain.FailContextOverflow},
		{"responses rate limited", domain.FormatOpenAIResponses, wireReply{Status: 429, Type: "application/json",
			Body: `{"error":{"type":"requests","code":"rate_limit_exceeded","message":"slow down"}}`}, domain.FailRateLimited},
		{"responses unavailable", domain.FormatOpenAIResponses, wireReply{Status: 503, Type: "text/plain", Body: "upstream down"},
			domain.FailUnavailable},
		{"responses context too long", domain.FormatOpenAIResponses, wireReply{Status: 400, Type: "application/json",
			Body: `{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}`},
			domain.FailContextOverflow},
	}
	for _, tt := range tests {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tt.name, stream), func(t *testing.T) {
				n := newNative(t, tt.reply)
				a := n.attempt(tt.format, nativeCfg(tt.format))
				if _, err := call(t, a, stream, hi()); err == nil {
					t.Fatal("call succeeded")
				}
				o := a.obs
				if got := domain.ClassifyHTTP(o.Status, o.RetryAfter, o.ErrBody, !o.Sent); got != tt.want {
					t.Fatalf("class %s, want %s (status %d, body %s)", got, tt.want, o.Status, o.ErrBody)
				}
				if got := len(n.requests()); got != 1 {
					t.Fatalf("SDK sent %d requests; it must not retry", got)
				}
			})
		}
	}
}

// A connection the upstream drops is one round trip, Interrupted: the SDK
// does not retry it either.
func TestNativeDroppedConnectionNotRetried(t *testing.T) {
	for _, f := range nativeFormats {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}))
		cfg := nativeCfg(f)
		cfg.BaseURL = srv.URL
		a := newRawAttempt(t, &upstream{hc: srv.Client()}, f, cfg)
		if _, err := call(t, a, true, hi()); err == nil {
			t.Fatalf("%s: call succeeded", f)
		}
		srv.Close()
		o := a.obs
		if got := domain.ClassifyHTTP(o.Status, o.RetryAfter, o.ErrBody, !o.Sent); got != domain.FailInterrupted {
			t.Errorf("%s: class %s", f, got)
		}
		if hits.Load() != 1 {
			t.Errorf("%s: %d requests; the SDK must not retry", f, hits.Load())
		}
	}
}
