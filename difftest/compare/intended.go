package compare

import (
	"fmt"
	"path"
	"strings"
)

// Intended is a decided difference between the old system and the new server: on a
// channel matching Channel (path.Match, e.g. "streams/*"; any channel when
// empty), in a frame whose
// event type is Type (any frame when empty), the leaf at Path is Old in the
// old transcript and New in the new server, both as show prints them ("<missing>" for
// an absent leaf). Path is dotted keys from the frame; "*" stands for one
// key or list index and "**" for any run of them. When Same is set it
// decides instead of Old and New, which then only describe the rule. Where,
// when set, also has to hold: it is given the old frame and the keys of the
// leaf, for a rule that only covers some of the objects Path reaches.
//
// A rule whose Old is missing and whose Path is empty (a whole frame) or
// ends in "*" over a list (an element of it) is an insertion: something only
// the new server sends, which shifts every frame or element after it, and
// it is never matched as a leaf. The first frame of a channel, or element
// of a list, it accepts (Type naming the new frame's type; Same, given Old
// and the element as show prints it, or New deciding; Where given the new
// frame and the element's keys) is taken out before the leaves are
// compared. A second one stays and is reported.
type Intended struct {
	ID       string
	Decision string // the M-number or plan id that decided it
	Channel  string
	Type     string
	Path     string
	Old      string
	New      string
	Same     func(old, new string) bool
	Where    func(oldFrame any, keys []seg) bool
}

// Applied is one leaf an Intended difference was found at.
type Applied struct {
	Rule    Intended
	Channel string // the channel it was found on
	Index   int
	Path    string // the concrete leaf, as Diff prints it
	Old     string
	New     string
}

func (a Applied) String() string { return a.label("intended") }

func (a Applied) label(kind string) string {
	return fmt.Sprintf("%s (%s %s): %s[%d] %s: old %s, new %s",
		kind, a.Rule.Decision, a.Rule.ID, a.Channel, a.Index, a.Path, a.Old, a.New)
}

// Registry lists the differences decided so far, each with where it was
// decided. Behaviour differences are fixed in the new server, not
// registered here.
var Registry = []Intended{
	{ID: "run-started-protocol-version", Decision: "M43 (migration/10-agui-upstream.md)",
		Channel: "streams/*", Type: "RUN_STARTED", Path: "event.protocolVersion", Old: missing, New: `"1.0"`},
	// Go's decoder names the body's Go type in this text; the old frontend
	// never reads it.
	{ID: "preferences-decode-type-name", Decision: "MP-21 (migration/05-backlog.md)",
		Channel: "http", Path: "body.error",
		Old: `"invalid preferences: json: cannot unmarshal string into Go value of type biz.PreferencesPatch"`,
		New: `"invalid preferences: json: cannot unmarshal string into Go value of type prefs.PreferencesPatch"`},
	// eino ADK's internal message id, which the old system leaked into
	// history extras; no client reads it and the new server persists its own format.
	{ID: "history-eino-msg-id", Decision: "M45", Channel: "http", Path: "**.extra._eino_msg_id",
		Old: "<id>", New: missing, Same: func(o, n string) bool { return n == missing && placeholderRE.MatchString(o) }},
	// A run's tool result has no uid in the new server: only an imported one keeps the
	// old uid (D-reh-5), and the old client keys a message without one by
	// its place in the session.
	{ID: "tool-result-no-uid", Decision: "D-reh-5 (architecture/06-decisions.md)", Channel: "http",
		Path: "body.messages.*.extra._message_uid", Old: "<id>", New: missing,
		Same: func(o, n string) bool { return n == missing && placeholderRE.MatchString(o) }, Where: inToolMessage},
	// Old single-tenant object keys had an empty user id (u/<path>); the new server's
	// identity/local owner is non-empty (u/<owner>/<path>). The rest of
	// the key must match.
	{ID: "object-key-owner-segment", Decision: "M45", Path: "**",
		Old: "u/<path>", New: "u/<owner>/<path>", Same: ownerSegmentOnly},
	// The usage summary names a row's owner by the account's subject, and
	// by the owner id when the owner has no account (D-mp42-6); the old
	// single-tenant system ran without login and had no owner id at all.
	{ID: "usage-owner-id", Decision: "D-mp42-6 (architecture/06-decisions.md)", Channel: "http",
		Path: "body.*.user_id", Old: `""`, New: "<id>",
		Same: func(o, n string) bool { return o == `""` && placeholderRE.MatchString(n) }},
	// The same row's name is the account's display name, which the local
	// account takes from the operating system user running the server, so
	// its value is the machine's; the old system had none.
	{ID: "usage-owner-name", Decision: "D-mp42-6 (architecture/06-decisions.md)", Channel: "http",
		Path: "body.*.user_name", Old: `""`, New: "<the server's user>",
		Same: func(o, n string) bool { return o == `""` && len(n) > 2 && strings.HasPrefix(n, `"`) }},
	// An attempt a retry or a channel switch replaced keeps its output in
	// history, and the stream's round_discard says so with preserved: true
	// (docs/interrupted-output.md). The old system does the same on its
	// fix/interrupted-output branch, which main 9fe5a2d does not have yet;
	// the recording of a later main takes the flag too.
	// Old main took eino's invoke line out of a tool error's text in PR #164
	// (1ec24b9, 11-07); 9fe5a2d (11-06) still shows "[LocalFunc] failed to
	// invoke tool, toolName=X, err=" in front of it, and the new server never does
	// (toolrt.ErrorText).
	{ID: "tool-error-invoke-line", Decision: "old PR #164 (fix/tool-error-text), not on main 9fe5a2d",
		Path: "**", Old: "the old text", New: "the old text without eino's invoke line", Same: invokeLineOnly},
	// The Chat Completions rows frame their stream with the reader the other
	// protocol rows share, so a stream that breaks while it is read names
	// the row in front of the cause where the old client wrapped the same
	// cause in its own words.
	{ID: "chat-stream-read-error", Decision: "Chat Completions on openai-go (docs/decisions.md)",
		Channel: "streams/*", Path: "event.value.error", Old: `"failed to receive stream chunk: <cause>"`,
		New: `"protocol: read chat stream: <cause>"`, Same: sameCause("failed to receive stream chunk: ", "protocol: read chat stream: ")},
	{ID: "round-discard-preserved", Decision: "interrupted-output (docs/interrupted-output.md; old fix/interrupted-output, not on main 9fe5a2d)",
		Channel: "streams/*", Type: "CUSTOM", Path: "event.value.preserved", Old: missing, New: "true"},
	// D-sch-1 closes every object of every tool's schema; the old
	// activate_skill was written by hand and left open.
	{ID: "activate-skill-closed", Decision: "D-sch-1 (architecture/06-decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.activate_skill.parameters.additionalProperties", Old: missing, New: "false"},
	// The old Agent was written by hand and left open, as activate_skill
	// was; D-sch-1 names it.
	{ID: "agent-closed", Decision: "D-sch-1 (architecture/06-decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.Agent.parameters.additionalProperties", Old: missing, New: "false"},

	// The server dates each piece of substantive content and the stream
	// carries the time, for the page's time labels; the old frontend reads
	// neither field. Normalized, a time is only "<ts>":
	// TestContentTimeSurvivesStreamEncoding pins the real one.
	{ID: "content-at", Decision: decidedLabels, Channel: "streams/*",
		Path: "event.contentAt", Old: missing, New: tsToken, Where: substantiveEvent},
	{ID: "previous-content-at", Decision: decidedLabels, Channel: "streams/*",
		Path: "event.previousContentAt", Old: missing, New: tsToken, Where: substantiveEvent},
	// A delivered input is dated the same way
	// (TestDeliveredNoticeKeepsTimingAndContinuity).
	{ID: "inbox-content-at", Decision: decidedLabels, Channel: "streams/*", Type: "CUSTOM",
		Path: "event.value.content_at", Old: missing, New: tsToken, Where: inCustom("inbox_delivered")},
	// History names the run that answered a message, the model that spoke
	// and when its content was made; TestHistoryShape pins the values.
	{ID: "history-label-extras", Decision: decidedLabels, Channel: "http",
		Path: "body.messages.*.extra", Old: missing, New: "label extras only", Same: labelExtras},
	{ID: "history-reply-run", Decision: decidedLabels, Channel: "http",
		Path: "body.messages.*.extra._reply_run", Old: missing, New: "<id>", Same: labelLeaf("_reply_run")},
	{ID: "history-speaker-model", Decision: decidedLabels, Channel: "http",
		Path: "body.messages.*.extra._speaker_model", Old: missing, New: "the scenario's model", Same: labelLeaf("_speaker_model")},
	{ID: "history-content-timing", Decision: decidedLabels, Channel: "http",
		Path: "body.messages.*.extra._content_timing", Old: missing, New: "spans of times", Same: labelLeaf("_content_timing")},

	// A context epoch or a changed system prompt announces the branch's
	// instructions hash on the stream, and history reports it; the old
	// frontend ignores both. The normalized transcript has no instructions
	// to hash, so only the hash's form is checked here:
	// TestBoundaryEpochCreationAcrossStartStates and
	// TestHistoryIncludesInstructionsHash pin the value.
	{ID: "context-state-event", Decision: decidedContext, Channel: "streams/*", Type: "CUSTOM",
		Old: missing, New: "a context_state event with the instructions hash", Same: contextStateFrame},
	{ID: "history-instructions-hash", Decision: decidedContext, Channel: "http",
		Path: "body.instructions_hash", Old: missing, New: "a sha256 hex", Same: sha256Hex},
	// What changes during a conversation is no longer in the tool
	// definitions but in the context snapshot, one user message at the head
	// of the conversation, before any compaction handoff: the skills list
	// of activate_skill, Read's space:/ line (so Read's description is the
	// old one again) and WebSearch's month. Scenarios run with memory off.
	{ID: "epoch-note", Decision: decidedContext, Channel: "upstream/*",
		Path: "messages.*", Old: missing, New: "the context snapshot's system-reminder", Same: epochNote, Where: atHead},
	{ID: "skills-in-context", Decision: decidedContext, Channel: "upstream/*",
		Path: "tools.defs.activate_skill.description", Old: "the first line and the skills", New: "a pointer to the context", Same: skillsMoved},
	{ID: "skills-enum-gone", Decision: decidedContext, Channel: "upstream/*",
		Path: "tools.defs.activate_skill.parameters.properties.name.enum", Old: "the skill names", New: missing, Same: skillNames},
	// WebSearch also cites inline, after the sentence it supports, instead
	// of a closing Sources list.
	{ID: "websearch-description", Decision: decidedContext + "; " + decidedCitations, Channel: "upstream/*",
		Path: "tools.defs.WebSearch.description", Old: show(text("websearch-description.old.txt")), New: show(text("websearch-description.new.txt"))},

	// The environment tools no longer assume a sandbox, and a sub-agent is
	// no longer told its environment is separate from the parent's.
	{ID: "query-environments-description", Decision: decidedEnvironment, Channel: "upstream/*",
		Path: "tools.defs.query_environments.description",
		Old:  show(text("query-environments-description.old.txt")), New: show(text("query-environments-description.new.txt"))},
	{ID: "use-environment-description", Decision: decidedEnvironment, Channel: "upstream/*",
		Path: "tools.defs.use_environment.description",
		Old:  show(text("use-environment-description.old.txt")), New: show(text("use-environment-description.new.txt"))},
	{ID: "use-environment-id-description", Decision: decidedEnvironment, Channel: "upstream/*",
		Path: "tools.defs.use_environment.parameters.properties.environment_id.description",
		Old:  show("environment ID to switch to; omit to create a new environment"), New: show("environment ID to switch to; omit to create a new container")},
	{ID: "subagent-context-environment", Decision: decidedEnvironment, Channel: "upstream/*",
		Path: "messages.*.text", Old: "the old note", New: "the old note without the separate environment",
		Same: textEdit(" Your environment is separate; to work on the parent's files, call query_environments with scope=all and then use_environment.", "")},

	// Agent starts a sub-agent and its first task, so a title is required
	// and session_id is gone: SendMessage continues a session, ListSessions
	// and ReadSession find and read one. Its description says so, says that
	// each later run reports to the original parent, and no longer calls
	// the sub-agent's environment separate or lists saved agents (they are
	// in the epoch's note; the old server's seeded common agent is gone,
	// D-agent-1).
	{ID: "agent-description", Decision: decidedSessions + "; " + decidedReports + "; " + decidedEnvironment + "; D-agent-1",
		Channel: "upstream/*", Path: "tools.defs.Agent.description",
		Old: show(text("agent-description.old.txt")), New: show(text("agent-description.new.txt"))},
	{ID: "agent-session-id-gone", Decision: decidedSessions, Channel: "upstream/*",
		Path: "tools.defs.Agent.parameters.properties.session_id", New: missing,
		Old: `{"description":"Continue a sub-agent started earlier in this conversation.","type":"string"}`},
	{ID: "agent-title-required", Decision: decidedSessions, Channel: "upstream/*",
		Path: "tools.defs.Agent.parameters.required.*", Old: missing, New: `"description"`},
	{ID: "list-sessions-tool", Decision: decidedSessions, Channel: "upstream/*",
		Path: "tools.defs.ListSessions", Old: missing, New: jsonFile("listsessions.json")},
	{ID: "read-session-tool", Decision: decidedSessions, Channel: "upstream/*",
		Path: "tools.defs.ReadSession", Old: missing, New: jsonFile("readsession.json")},
	{ID: "send-message-tool", Decision: decidedSessions, Channel: "upstream/*",
		Path: "tools.defs.SendMessage", Old: missing, New: jsonFile("sendmessage.json")},

	// Multiple exec_command calls in one response run serially in call order
	// (each waiting for the previous one to finish or yield), so its description
	// no longer asks the model to issue independent commands in parallel in one
	// message and explains yield_time_ms for long commands.
	{ID: "exec-command-description", Decision: decidedToolBarrier, Channel: "upstream/*",
		Path: "tools.defs.exec_command.description",
		Old:  show(text("exec-command-description.old.txt")), New: show(text("exec-command-description.new.txt"))},
	// exec_command's foreground yield bounds align with Claude Code's Bash
	// (2m default, 10m max) instead of Codex's 10s / 30s.
	{ID: "exec-command-yield-bounds", Decision: "exec_command yield bounds (docs/decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.exec_command.parameters.properties.yield_time_ms.description",
		Old:  show("How long to wait for output before yielding. Defaults to 10000 ms; bounded to 250-30000 ms. Timing has some overhead: to wait for a command to finish, set it a little longer than you expect the command to take."),
		New:  show("How long to wait for output before yielding. Defaults to 120000 ms; bounded to 250-600000 ms. Timing has some overhead: to wait for a command to finish, set it a little longer than you expect the command to take.")},

	// cloud_pull and cloud_push compare both size and SHA-256 content hash
	// rather than size alone, so their descriptions state that accurately.
	{ID: "cloud-pull-description", Decision: "D-mp46-2 (architecture/06-decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.cloud_pull.description", Old: "size-only diff", New: "size and SHA-256 content hash",
		Same: textEdit(
			"skips files with matching size (size-only diff, not content hash — files changed without size change will not be re-synced)",
			"skips files with matching size and SHA-256 content hash",
		)},
	{ID: "cloud-push-description", Decision: "D-mp46-2 (architecture/06-decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.cloud_push.description", Old: "size-only diff", New: "size and SHA-256 content hash",
		Same: textEdit(
			"skips files with matching size (size-only diff, not content hash)",
			"skips files with matching size and SHA-256 content hash",
		)},

	// Chat mode omits all tools (including EveryRun background/ask tools); agent
	// runs still declare them. Scoped to frames whose old tool set held only
	// the three legacy EveryRun tools so tool drops on agent runs still fail.
	{ID: "chat-no-every-run-tools", Decision: "chat mode omits tools (docs/decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.*", Old: "a legacy EveryRun tool", New: missing,
		Same:  func(o, n string) bool { return o != missing && n == missing },
		Where: onlyOldEveryRunTools},

	// Main-session agent runs offer SetSessionTitle so the assistant can rename
	// the conversation when asked or when the topic clearly shifts.
	{ID: "set-session-title-tool", Decision: "session title summarization", Channel: "upstream/*",
		Path: "tools.defs.SetSessionTitle", Old: missing, New: jsonFile("setsessiontitle.json")},

	{ID: "plan-definition-name", Decision: decidedTodo, Channel: "upstream/*", Path: "tools.defs.TodoWrite.name", Old: show("TodoWrite"), New: show("update_plan")},
	{ID: "plan-call-name", Decision: decidedTodo, Channel: "upstream/*", Path: "messages.*.tool_calls.*.Name", Old: show("TodoWrite"), New: show("update_plan")},
	{ID: "plan-stream-name", Decision: decidedTodo, Channel: "streams/*", Type: "TOOL_CALL_START", Path: "event.toolCallName", Old: show("TodoWrite"), New: show("update_plan")},
	// update_plan supports incremental updates (advance, done, start), drops
	// activeForm from its schema, returns a concise transition summary, and
	// emits a todo display snapshot via tool_result_metadata.
	{ID: "todowrite-description", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.description",
		Old:  show(text("todowrite-description.old.txt")), New: show(text("todowrite-description.new.txt"))},
	{ID: "todowrite-required-gone", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.required",
		Old:  `["todos"]`, New: missing},
	{ID: "todowrite-advance-param", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.advance",
		Old:  missing, New: `{"description":"Complete the current in_progress step and start the next pending step. Mutually exclusive with todos, done, and start.","type":"boolean"}`},
	{ID: "todowrite-done-param", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.done",
		Old:  missing, New: `{"description":"1-based step numbers to mark completed. Mutually exclusive with todos and advance.","items":{"type":"integer"},"type":"array"}`},
	{ID: "todowrite-start-param", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.start",
		Old:  missing, New: `{"description":"1-based step number to mark in_progress, suspending any other active step. Mutually exclusive with todos and advance.","type":"integer"}`},
	{ID: "todowrite-todos-description", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.todos.description",
		Old:  show("The updated todo list"), New: show("Full task list to initialize, replace, or clear (pass [] to clear). Mutually exclusive with advance, done, and start.")},
	{ID: "todowrite-activeform-gone", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.todos.items.properties.activeForm",
		Old:  `{"description":"Present continuous form for the spinner (e.g. 'Running tests')","type":"string"}`, New: missing},
	{ID: "todowrite-content-description", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.todos.items.properties.content.description",
		Old:  show("Imperative task description (e.g. 'Run tests')"), New: show("Short step description (at most ~7 words, no leading numbering)")},
	{ID: "todowrite-status-description", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.todos.items.properties.status.description",
		Old:  show("Current task state"), New: show("Current step state")},
	{ID: "todowrite-activeform-required-gone", Decision: decidedTodo, Channel: "upstream/*",
		Path: "tools.defs.TodoWrite.parameters.properties.todos.items.required.*",
		Old:  `"activeForm"`, New: missing},
	{ID: "todowrite-result-text", Decision: decidedTodo, Channel: "streams/*", Type: "TOOL_CALL_RESULT",
		Path: "event.content", Old: show(oldTodoResultText), New: "formatted TodoWrite transition summary", Same: todoResultText},
	{ID: "todowrite-upstream-result-text", Decision: decidedTodo, Channel: "upstream/*",
		Path: "messages.*.text", Old: show(oldTodoResultText), New: "formatted TodoWrite transition summary",
		Same: todoResultText, Where: inToolMessage},
	{ID: "todowrite-result-metadata", Decision: decidedTodo, Channel: "streams/*", Type: "CUSTOM",
		Old: missing, New: "a tool_result_metadata event carrying a todo snapshot", Same: todoResultMetadataFrame},
}

func (r Intended) matches(ch string, oldFrame, newFrame any, keys []seg, o, n string) bool {
	if r.inserts() || !r.onChannel(ch) {
		return false
	}
	if r.Type != "" && (frameType(oldFrame) != r.Type || frameType(newFrame) != r.Type) {
		return false
	}
	if !globMatch(strings.Split(r.Path, "."), keys) {
		return false
	}
	if r.Where != nil && !r.Where(oldFrame, keys) {
		return false
	}
	if r.Same != nil {
		return r.Same(o, n)
	}
	return o == r.Old && n == r.New
}

func (r Intended) inserts() bool {
	return r.Old == missing && (r.Path == "" || strings.HasSuffix(r.Path, "*"))
}

func (r Intended) removesListElem() bool {
	return r.New == missing && strings.HasSuffix(r.Path, ".*")
}

// onType reports whether an insertion applies to the new frame f.
func (r Intended) onType(f any) bool { return r.Type == "" || frameType(f) == r.Type }

func (r Intended) onChannel(ch string) bool {
	ok, _ := path.Match(r.Channel, ch)
	return r.Channel == "" || ok
}

// accepts reports whether an insertion takes out v, a frame or element of
// the new transcript.
func (r Intended) accepts(v any) bool {
	if r.Same != nil {
		return r.Same(missing, show(v))
	}
	return show(v) == r.New
}

// acceptsOld reports whether a list-element removal takes out v from the old
// transcript.
func (r Intended) acceptsOld(v any) bool {
	if r.Same != nil {
		return r.Same(show(v), missing)
	}
	return show(v) == r.Old
}

func frameType(f any) string {
	m, _ := f.(map[string]any)
	ev, _ := m["event"].(map[string]any)
	t, _ := ev["type"].(string)
	return t
}

// IntendedReport is one line per applied difference, "" for none.
func IntendedReport(applied []Applied) string {
	lines := make([]string, len(applied))
	for i, a := range applied {
		lines[i] = a.String()
	}
	return strings.Join(lines, "\n")
}
