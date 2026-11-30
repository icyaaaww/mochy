package runevent

import "encoding/json"

// CUSTOM event names a run stream carries besides round_reset.
const (
	MessageUsageName       = "message_usage"
	InboxDeliveredName     = "inbox_delivered"
	InboxWithdrawnName     = "inbox_withdrawn"
	AskUserQuestionName    = "ask_user_question"
	ToolResultMetadataName = "tool_result_metadata"
	// ImageContentName carries one image of a model reply (EditImages).
	ImageContentName      = "image_content"
	ReasoningDurationName = "reasoning_duration"
	MachineMountName      = "machine_mount"
)

// MachineMount is the value of machine_mount: the machine the agent's
// approved request mounted on the conversation during the run.
type MachineMount struct {
	MachineID string `json:"machine_id"`
}

// Usage is the token usage of one round.
type Usage struct {
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	Total      int64 `json:"total"`
}

// MessageUsage is the value of message_usage: the usage history returns for
// that message.
type MessageUsage struct {
	MessageID string `json:"message_id"`
	Usage     Usage  `json:"usage"`
}

// ReasoningDuration is the value of reasoning_duration, sent after the
// REASONING_END of the thought it timed: the round's thinking time so far,
// the value history keeps on that message.
type ReasoningDuration struct {
	MessageID  string `json:"message_id"`
	DurationMS int64  `json:"duration_ms"`
}

// Inbox entry kinds.
const (
	InboxUserMessage      = "user_message"
	InboxTaskNotification = "task_notification"
)

// InboxEntry is the value of inbox_delivered; inbox_withdrawn carries a
// list of them. Message is the delivered message in the history shape;
// Files holds any stored image attachments ("<mime>;<key>").
type InboxEntry struct {
	ContentAt int64           `json:"content_at,omitzero"`
	Item      string          `json:"item"`
	Seq       int64           `json:"seq"`
	Kind      string          `json:"kind"`
	Key       string          `json:"key,omitempty"`
	MessageID string          `json:"message_id,omitempty"`
	Message   json.RawMessage `json:"message,omitempty"`
	Files     []string        `json:"files,omitempty"`
}

// Question statuses of ask_user_question.
const (
	QuestionPending    = "pending"
	QuestionAnswered   = "answered"
	QuestionTimedOut   = "timed_out"
	QuestionCancelled  = "cancelled"
	QuestionSuperseded = "superseded"
)

// AskUserQuestion is the value of ask_user_question. ExpiresInMS and
// TimeoutMS are set while the question is pending.
type AskUserQuestion struct {
	QuestionID  string          `json:"question_id,omitempty"`
	ToolCallID  string          `json:"tool_call_id"`
	Status      string          `json:"status"`
	Engaged     bool            `json:"engaged,omitempty"`
	ExpiresInMS *int64          `json:"expires_in_ms,omitempty"`
	TimeoutMS   int64           `json:"timeout_ms,omitempty"`
	Prompt      json.RawMessage `json:"prompt,omitempty"`
}

// ToolResultMetadata is the value of tool_result_metadata: display-only
// data of a tool result that never reaches the model. Each optional field
// holds the metadata its tool writes. The server writes the event in the
// Tx that commits its result, right after the result's TOOL_CALL_RESULT;
// an older log may hold it later, with other events in between.
type ToolResultMetadata struct {
	ToolCallID      string          `json:"tool_call_id"`
	AskUserQuestion json.RawMessage `json:"ask_user_question,omitempty"`
	BackgroundTask  json.RawMessage `json:"background_task,omitempty"`
	Subagent        json.RawMessage `json:"subagent,omitempty"`
	WebFetch        json.RawMessage `json:"web_fetch,omitempty"`
	ToolOutput      json.RawMessage `json:"tool_output,omitempty"`
}

// TaskRunning is the status of a BackgroundTask a receipt names.
const TaskRunning = "running"

// BackgroundTask is tool_result_metadata.background_task: the task a
// receipt says the call went on as, which the old frontend's tool card
// follows in the task list (old toolmeta.BackgroundTaskMeta).
type BackgroundTask struct {
	TaskID string `json:"task_id"`
	Status string `json:"status"`
}
