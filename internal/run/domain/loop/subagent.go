package loop

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// ToolAgent is the sub-agent delegation tool's model-facing name.
const ToolAgent = "Agent"

// How a sub-agent ended, as its result and its card name it.
const (
	SubagentCompleted     = "completed"
	SubagentMaxIterations = "max_iterations"
	SubagentCancelled     = "cancelled"
	SubagentError         = "error"
)

// MaxSubagentResultBytes bounds the final message a result carries inline,
// like any other tool output; the full text stays in the child's
// conversation.
const MaxSubagentResultBytes = 30_000

// SubagentStatus is how a delegated run that ended with status (an
// execution status) and failure kind ended: out of rounds is
// max_iterations, a stop cancelled, any other failure an error.
func SubagentStatus(status string, failure FailureKind) string {
	switch {
	case status == "completed":
		return SubagentCompleted
	case status == "cancelled":
		return SubagentCancelled
	case failure == runevent.FailureBudgetExhausted:
		return SubagentMaxIterations
	}
	return SubagentError
}

// SubagentResult is what the delegating call reads once the sub-agent
// ended: how it ended, where it ran (its branch is the old session, its
// tree the conversation, env its environment, "" for none, and ParentEnv
// the reader's, "" before it has one), the error the user saw for an error
// on one line, then its last non-blank answer inside <result> (old
// formatSubagentResult). With both environments known it says whether they
// are the same.
type SubagentResult struct {
	Run                   kernel.RunID
	BackgroundWorkPending bool
	Status                string
	Branch                kernel.BranchID
	Tree                  kernel.TreeID
	Env                   string
	ParentEnv             string
	Error                 string
	Text                  string
}

func (r SubagentResult) String() string {
	env := r.Env
	if env == "" {
		env = "none"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "status: %s\nsession_id: %s\nconversation_id: %s\nenvironment_id: %s\n", r.Status, r.Branch, r.Tree, env)
	if r.Env != "" && r.ParentEnv != "" {
		fmt.Fprintf(&b, "same_environment: %t\n", r.Env == r.ParentEnv)
	}
	fmt.Fprintf(&b, "run_id: %s\nbackground_work_pending: %t\n", r.Run, r.BackgroundWorkPending)
	if r.BackgroundWorkPending {
		b.WriteString("note: This run has stopped, but background work remains. This may be an interim result; later runs will report back.\n")
	} else {
		b.WriteString("note: This run has ended. You can continue this sub-agent using session_id.\n")
	}
	if r.Status == SubagentError && r.Error != "" {
		fmt.Fprintf(&b, "error: %s\n", strings.ReplaceAll(r.Error, "\n", " "))
	}
	text := r.Text
	switch {
	case strings.TrimSpace(text) == "" && r.Status == SubagentCompleted:
		b.WriteString("\nThe sub-agent finished without a final message.")
		return b.String()
	case strings.TrimSpace(text) == "":
		b.WriteString("\nThe sub-agent produced no final message before stopping.")
		return b.String()
	case r.Status != SubagentCompleted:
		b.WriteString("\nThe sub-agent stopped early; its last message follows and may be partial.\n")
	}
	b.WriteString("\n<result>\n")
	if len(text) > MaxSubagentResultBytes {
		kept := utf8Prefix(text, MaxSubagentResultBytes)
		fmt.Fprintf(&b, "%s\n[truncated: %d bytes omitted; continue the sub-agent with session_id to ask for specific parts]\n",
			kept, len(text)-len(kept))
	} else {
		b.WriteString(text + "\n")
	}
	b.WriteString("</result>")
	return b.String()
}

func utf8Prefix(s string, limit int) string {
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// SubagentContext is the hidden note a sub-agent starts with: who started
// it, that its last message is its result, and where the parent's files
// live. A fork continues the parent's conversation, so it is told that
// the request above to delegate is its own task.
func SubagentContext(parentTree kernel.TreeID, parentBranch kernel.BranchID, parentEnv string, fork bool) string {
	if parentEnv == "" {
		parentEnv = "none"
	}
	seen := "It cannot see this conversation"
	if fork {
		seen = "You continue its conversation on a new branch, so the turns above include the request to delegate this task: do it yourself. It does not see what you do here"
	}
	return fmt.Sprintf(`<subagent-context>
Another agent started you through its Agent tool to handle a delegated task. The next message is its instructions. %s: your final message is returned to it as your result, so make that message complete and self-contained.
Parent conversation: %s (session %s).
Parent environment: %s.
</subagent-context>`, seen, parentTree, parentBranch, parentEnv)
}

// TruncateRunes is s cut to its first n runes: a sub-agent's title.
func TruncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
