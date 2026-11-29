package loop

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/runevent"
)

// Old TestSubagentStatus and TestSubagentSyncResultStatusThroughRun (the
// mapping): out of rounds is max_iterations, a stop cancelled, any other
// failure an error.
func TestSubagentStatus(t *testing.T) {
	for _, c := range []struct {
		status  string
		failure FailureKind
		want    string
	}{
		{"completed", "", SubagentCompleted},
		{"cancelled", "", SubagentCancelled},
		{"failed", runevent.FailureBudgetExhausted, SubagentMaxIterations},
		{"failed", runevent.FailureUnavailable, SubagentError},
		{"timed_out", "", SubagentError},
	} {
		if got := SubagentStatus(c.status, c.failure); got != c.want {
			t.Errorf("SubagentStatus(%s, %s) = %s, want %s", c.status, c.failure, got, c.want)
		}
	}
}

// Old TestCopyMatchesBaseline (the result and context half): the texts are
// the old golden ones word for word, but for the context's environment
// line: a sub-agent can work where its parent does (a default machine), so
// it no longer says the environments are separate.
func TestSubagentTextsMatchBaseline(t *testing.T) {
	for name, c := range map[string]struct{ got, want string }{
		"result.completed": {SubagentResult{Run: "r1", Status: SubagentCompleted, Branch: "s1", Tree: "t1", Env: "env1", Text: "the answer"}.String(),
			"status: completed\nsession_id: s1\nconversation_id: t1\nenvironment_id: env1\nrun_id: r1\nbackground_work_pending: false\nnote: This run has ended. You can continue this sub-agent using session_id.\n\n<result>\nthe answer\n</result>"},
		"result.same_env": {SubagentResult{Run: "r1", Status: SubagentCompleted, Branch: "s1", Tree: "t1", Env: "env1", ParentEnv: "env1", Text: "the answer"}.String(),
			"status: completed\nsession_id: s1\nconversation_id: t1\nenvironment_id: env1\nsame_environment: true\nrun_id: r1\nbackground_work_pending: false\nnote: This run has ended. You can continue this sub-agent using session_id.\n\n<result>\nthe answer\n</result>"},
		"result.other_env": {SubagentResult{Run: "r1", Status: SubagentCompleted, Branch: "s1", Tree: "t1", Env: "env1", ParentEnv: "env2", Text: "the answer"}.String(),
			"status: completed\nsession_id: s1\nconversation_id: t1\nenvironment_id: env1\nsame_environment: false\nrun_id: r1\nbackground_work_pending: false\nnote: This run has ended. You can continue this sub-agent using session_id.\n\n<result>\nthe answer\n</result>"},
		"result.empty": {SubagentResult{Run: "r1", Status: SubagentCompleted, Branch: "s1", Tree: "t1"}.String(),
			"status: completed\nsession_id: s1\nconversation_id: t1\nenvironment_id: none\nrun_id: r1\nbackground_work_pending: false\nnote: This run has ended. You can continue this sub-agent using session_id.\n\nThe sub-agent finished without a final message."},
		"result.cancelled": {SubagentResult{Run: "r1", Status: SubagentCancelled, Branch: "s1", Tree: "t1", Text: "the answer"}.String(),
			"status: cancelled\nsession_id: s1\nconversation_id: t1\nenvironment_id: none\nrun_id: r1\nbackground_work_pending: false\nnote: This run has ended. You can continue this sub-agent using session_id.\n\nThe sub-agent stopped early; its last message follows and may be partial.\n\n<result>\nthe answer\n</result>"},
		"result.error": {SubagentResult{Run: "r1", Status: SubagentError, Branch: "s1", Tree: "t1", Error: FailureText("", "", "boom")}.String(),
			"status: error\nsession_id: s1\nconversation_id: t1\nenvironment_id: none\nrun_id: r1\nbackground_work_pending: false\nnote: This run has ended. You can continue this sub-agent using session_id.\nerror: 服务端内部错误：boom\n\nThe sub-agent produced no final message before stopping."},
		"subagent_context.fresh": {SubagentContext("parent-tree", "", "", false),
			"<subagent-context>\nAnother agent started you through its Agent tool to handle a delegated task. The next message is its instructions. It cannot see this conversation: your final message is returned to it as your result, so make that message complete and self-contained.\nParent conversation: parent-tree (session ).\nParent environment: none.\n</subagent-context>"},
		"subagent_context.fork": {SubagentContext("parent-tree", "", "", true),
			"<subagent-context>\nAnother agent started you through its Agent tool to handle a delegated task. The next message is its instructions. You continue its conversation on a new branch, so the turns above include the request to delegate this task: do it yourself. It does not see what you do here: your final message is returned to it as your result, so make that message complete and self-contained.\nParent conversation: parent-tree (session ).\nParent environment: none.\n</subagent-context>"},
	} {
		if c.got != c.want {
			t.Errorf("%s =\n%q\nwant\n%q", name, c.got, c.want)
		}
	}
}

// Old TestFormatSubagentResult: an error is one line, a partial answer is
// marked, and a long answer is cut on a UTF-8 boundary with the hint.
func TestFormatSubagentResult(t *testing.T) {
	partial := SubagentResult{Run: "r1", Status: SubagentCancelled, Text: "half", Error: "x"}.String()
	if !strings.Contains(partial, "may be partial") || !strings.Contains(partial, "half") || strings.Contains(partial, "error:") {
		t.Fatalf("partial:\n%s", partial)
	}
	upstream := SubagentResult{Run: "r1", Status: SubagentError, Error: "电脑连接中断\nsecond line"}.String()
	if !strings.Contains(upstream, "error: 电脑连接中断 second line\n") {
		t.Fatalf("upstream:\n%s", upstream)
	}
	long := strings.Repeat("界", MaxSubagentResultBytes)
	cut := SubagentResult{Run: "r1", Status: SubagentCompleted, Text: long}.String()
	if len(cut) > MaxSubagentResultBytes+500 || !strings.Contains(cut, "界\n[truncated:") ||
		!strings.Contains(cut, "continue the sub-agent with session_id") {
		t.Fatalf("truncated result length %d", len(cut))
	}
	if got := TruncateRunes(strings.Repeat("é", 81), 80); got != strings.Repeat("é", 80) {
		t.Fatalf("title %q", got)
	}
}
