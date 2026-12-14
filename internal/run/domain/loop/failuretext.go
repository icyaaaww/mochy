package loop

import (
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// Fixed failure texts, as main 0fe2cfe internal/biz/run_stop.go errorText
// shows them (M42). They say what happened, to the user and to a parent
// agent alike, and never which button to press.
const (
	TextMachineUnavailable       = "绑定的电脑离线或客户端过旧，无法发送模型请求"
	TextMachineDisconnected      = "电脑连接中断"
	TextThinkingSignatureInvalid = "模型服务拒绝了历史思考内容的签名"
	TextCreditsExhausted         = "该渠道余额已用完"
	TextNoModelChannel           = "没有可用的模型渠道，请先在设置中添加"
	TextNoOtherChannel           = "没有其他可切换的渠道"
	TextUnknownChannel           = "该渠道不能提供当前模型"
	TextSubagentCapacity         = "too many sub-agents running in this conversation tree; wait for some to finish or do the task yourself"
	TextOutputTruncated          = "输出达到上限被截断"
	TextWindowTruncated          = "上下文窗口已满，输出被截断"
	TextImageUndeliverable       = "图片无法发送给模型"
	TextInternal                 = "服务端内部错误"
)

// budgetCause is the text of eino's adk.ErrExceedMaxIterations, the cause
// the old system showed for a run out of rounds.
const budgetCause = "exceeds max iterations"

var fixedTexts = map[FailureKind]string{
	runevent.FailureMachineUnavailable:       TextMachineUnavailable,
	runevent.FailureMachineDisconnected:      TextMachineDisconnected,
	runevent.FailureThinkingSignatureInvalid: TextThinkingSignatureInvalid,
	runevent.FailureCreditsExhausted:         TextCreditsExhausted,
	runevent.FailureNoModelChannel:           TextNoModelChannel,
	runevent.FailureNoOtherChannel:           TextNoOtherChannel,
	runevent.FailureUnknownChannel:           TextUnknownChannel,
	runevent.FailureSubagentCapacity:         TextSubagentCapacity,
}

// FailureText is the one text a run's failure shows: live, on reconnect,
// and to a parent agent. finish is the provider's finish reason of a round
// cut short; cause is the failure's text without the layers the run put
// around it.
func FailureText(kind FailureKind, finish, cause string) string {
	if t, ok := fixedTexts[kind]; ok {
		return t
	}
	switch kind {
	case runevent.FailureOutputTruncated:
		if modeldomain.ClassifyFinish(finish) == modeldomain.FinishWindow {
			return TextWindowTruncated
		}
		return TextOutputTruncated
	case runevent.FailureContentFiltered:
		if finish != "" {
			return "输出被提前终止（" + finish + "）"
		}
		return upstreamText(cause)
	case runevent.FailureImageUndeliverable:
		if cause != "" {
			return cause
		}
		return TextImageUndeliverable
	case runevent.FailureAuth, runevent.FailureRateLimited, runevent.FailureQuota, runevent.FailureUnavailable,
		runevent.FailureBadRequest, runevent.FailureContextOverflow, runevent.FailureInterrupted:
		return upstreamText(cause)
	case runevent.FailureBudgetExhausted:
		return internalText(budgetCause)
	}
	return internalText(cause)
}

// upstreamText keeps an upstream's text as it is; with none it is an
// internal failure.
func upstreamText(cause string) string {
	if cause == "" {
		return TextInternal
	}
	return cause
}

func internalText(cause string) string {
	if cause == "" {
		return TextInternal
	}
	return TextInternal + "：" + cause
}
