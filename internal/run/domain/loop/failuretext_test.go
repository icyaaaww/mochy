package loop

import (
	"testing"

	"github.com/mochyai/mochy/internal/runevent"
)

// Ports of the old errorText cases (internal/biz/run_error_text_test.go,
// internal/api/chat_test.go runErrorCode): a fixed kind shows its fixed
// text whatever the cause, an upstream kind its cause as it is, an
// internal one the cause after a note.
func TestFailureText(t *testing.T) {
	const private = "private upstream details"
	tests := []struct {
		kind   FailureKind
		finish string
		cause  string
		want   string
	}{
		{runevent.FailureMachineUnavailable, "", private, "绑定的电脑离线或客户端过旧，无法发送模型请求"},
		{runevent.FailureMachineDisconnected, "", "model request: " + private, "电脑连接中断"},
		{runevent.FailureThinkingSignatureInvalid, "", private, "模型服务拒绝了历史思考内容的签名"},
		{runevent.FailureCreditsExhausted, "", private, "该渠道余额已用完"},
		{runevent.FailureNoModelChannel, "", "model: model has no bound channel", "没有可用的模型渠道，请先在设置中添加"},
		{runevent.FailureNoOtherChannel, "", "", "没有其他可切换的渠道"},
		{runevent.FailureUnknownChannel, "", "", "该渠道不能提供当前模型"},
		{runevent.FailureSubagentCapacity, "", "", "too many sub-agents running in this conversation tree; wait for some to finish or do the task yourself"},
		{runevent.FailureOutputTruncated, "length", "", "输出达到上限被截断"},
		{runevent.FailureOutputTruncated, "MAX_TOKENS", "", "输出达到上限被截断"},
		{runevent.FailureOutputTruncated, "model_context_window_exceeded", "", "上下文窗口已满，输出被截断"},
		{runevent.FailureContentFiltered, "content_filter", "", "输出被提前终止（content_filter）"},
		{runevent.FailureContentFiltered, "SAFETY", "", "输出被提前终止（SAFETY）"},
		{runevent.FailureContentFiltered, "", "blocked by policy", "blocked by policy"},
		{runevent.FailureAuth, "", "401 invalid key", "401 invalid key"},
		{runevent.FailureRateLimited, "", "429 slow down", "429 slow down"},
		{runevent.FailureQuota, "", "quota exceeded", "quota exceeded"},
		{runevent.FailureUnavailable, "", "503 overloaded", "503 overloaded"},
		{runevent.FailureBadRequest, "", "400 bad", "400 bad"},
		{runevent.FailureContextOverflow, "", "prompt too long", "prompt too long"},
		{runevent.FailureInterrupted, "", "stream reset", "stream reset"},
		{runevent.FailureInterrupted, "", "", "服务端内部错误"},
		{runevent.FailureImageUndeliverable, "", "第 1 张图片无法发送给模型：大小 35.0 MiB 超过上限 32.0 MiB", "第 1 张图片无法发送给模型：大小 35.0 MiB 超过上限 32.0 MiB"},
		{runevent.FailureImageUndeliverable, "", "", "图片无法发送给模型"},
		{runevent.FailureInternal, "", "dial tcp 10.0.0.1:5432: connection refused", "服务端内部错误：dial tcp 10.0.0.1:5432: connection refused"},
		{runevent.FailureInternal, "", "", "服务端内部错误"},
		{runevent.FailureBudgetExhausted, "", "", "服务端内部错误：exceeds max iterations"},
		{"some_new_kind", "", "boom", "服务端内部错误：boom"},
	}
	for _, tt := range tests {
		if got := FailureText(tt.kind, tt.finish, tt.cause); got != tt.want {
			t.Errorf("FailureText(%s, %q, %q) = %q, want %q", tt.kind, tt.finish, tt.cause, got, tt.want)
		}
	}
}

// STOP and an empty finish reason end no run: a round that ends with
// either is complete, so it has no failure text to show.
func TestCompleteFinishIsNoFailure(t *testing.T) {
	for _, r := range []string{"STOP", "stop", ""} {
		if _, ok := cutFailure(ClassifyFinish(r).Stop()); ok {
			t.Errorf("finish %q is a failure", r)
		}
	}
}
