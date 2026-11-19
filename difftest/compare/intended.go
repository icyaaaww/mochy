package compare

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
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

var (
	// A leaf as show prints it; json.Marshal escapes < and >.
	placeholderRE = regexp.MustCompile(`^"\\u003cid\d+\\u003e"$`)
	// ownerSegRE is the owner segment the new server adds to an object key; owner ids
	// are 32 lowercase hex digits (identity/app newOwnerID).
	ownerSegRE = regexp.MustCompile(`\bu/[0-9a-f]{32}/`)
)

// Registry lists the differences decided so far (M43, M45). Behaviour
// differences are fixed in the new server, not registered here.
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
	// its place in the session. With the eino id (M45) that was all the old
	// result had in extra, so the new server has no extra at all.
	{ID: "tool-result-no-extra", Decision: "D-reh-5, M45 (architecture/06-decisions.md)", Channel: "http",
		Path: "body.messages.*.extra", Old: `{"_eino_msg_id":"<id>","_message_uid":"<id>"}`, New: missing,
		Same: oldToolExtra, Where: inToolMessage},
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
	{ID: "round-discard-preserved", Decision: "interrupted-output (docs/interrupted-output.md; old fix/interrupted-output, not on main 9fe5a2d)",
		Channel: "streams/*", Type: "CUSTOM", Path: "event.value.preserved", Old: missing, New: "true"},
	// The new server reads the user's cloud space through Read with a files:// path
	// rather than the old cloud tools; Read's description says so.
	{ID: "read-files-prefix", Decision: "D-tools-8 (architecture/03-context-13-tools.md)", Channel: "upstream/*",
		Path: "tools.defs.Read.description", Old: "the old text", New: "the old text and a files:// line",
		Same: textEdit("- Use offset and limit to paginate through large files.\n",
			"- Use offset and limit to paginate through large files.\n- A file_path starting with files:// reads the user's cloud space.\n")},
	// D-sch-1 closes every object of every tool's schema; the old
	// activate_skill was written by hand and left open.
	{ID: "activate-skill-closed", Decision: "D-sch-1 (architecture/06-decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.activate_skill.parameters.additionalProperties", Old: missing, New: "false"},
	// The old Agent was written by hand and left open, as activate_skill
	// was; D-sch-1 names it.
	{ID: "agent-closed", Decision: "D-sch-1 (architecture/06-decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.Agent.parameters.additionalProperties", Old: missing, New: "false"},
	// The old server wrote a common agent at start, and without login its
	// empty owner was every caller's, so Agent listed it; the new server writes no
	// built-in agent (D-agent-1), and the list is the owner's saved agents,
	// of which these scenarios have none (D-s12-3).
	{ID: "agent-no-seeded-common", Decision: "D-agent-1, D-s12-3 (architecture/06-decisions.md)", Channel: "upstream/*",
		Path: "tools.defs.Agent.description", Old: "... Saved agents: agent_common", New: "the old text without the list",
		Same: textEdit("\n\nSaved agents (agent_id: name: description):\n- agent_common: common: Built-in debug agent with all available tools", "")},
}

// textEdit is a Same for a string leaf: new is old with from replaced by to,
// once, and the two differ.
func textEdit(from, to string) func(o, n string) bool { return textEdits(from, to) }

// textEdits is textEdit for several edits of one leaf, given as from, to
// pairs and made in order: each from must be in the text the edits before
// it left.
func textEdits(pairs ...string) func(o, n string) bool {
	return func(o, n string) bool {
		var ov, nv string
		if json.Unmarshal([]byte(o), &ov) != nil || json.Unmarshal([]byte(n), &nv) != nil {
			return false
		}
		want := ov
		for i := 0; i+1 < len(pairs); i += 2 {
			if !strings.Contains(want, pairs[i]) {
				return false
			}
			want = strings.Replace(want, pairs[i], pairs[i+1], 1)
		}
		return ov != nv && want == nv
	}
}

var invokeLineRE = regexp.MustCompile(`\[(?:Enhanced)?LocalFunc\] failed to invoke tool, toolName=[^,]*, err=`)

// invokeLineOnly reports whether new is the string old with eino's invoke
// line taken out of it, once, and nothing else changed.
func invokeLineOnly(o, n string) bool {
	var ov, nv string
	if json.Unmarshal([]byte(o), &ov) != nil || json.Unmarshal([]byte(n), &nv) != nil {
		return false
	}
	return invokeLineRE.MatchString(ov) && invokeLineRE.ReplaceAllString(ov, "") == nv
}

// oldToolExtra reports whether old is an extra holding only the eino id
// and the uid, both ids, and new is no extra.
func oldToolExtra(o, n string) bool {
	var extra map[string]any
	if n != missing || json.Unmarshal([]byte(o), &extra) != nil || len(extra) != 2 {
		return false
	}
	for _, k := range []string{"_eino_msg_id", "_message_uid"} {
		id, _ := extra[k].(string)
		if !placeholderRE.MatchString(show(id)) {
			return false
		}
	}
	return true
}

// inToolMessage reports whether the leaf is in a message whose role is
// tool: the nearest object above it that has a role.
func inToolMessage(frame any, keys []seg) bool {
	for i := len(keys); i > 0; i-- {
		v, ok := lookup(frame, keys[:i])
		if m, isMap := v.(map[string]any); ok && isMap {
			if role, has := m["role"]; has {
				return role == "tool"
			}
		}
	}
	return false
}

// ownerSegmentOnly reports whether new is old with an owner segment
// inserted after each "u/" of an object key, and nothing else changed.
func ownerSegmentOnly(old, new string) bool {
	if !strings.HasPrefix(old, `"`) || !ownerSegRE.MatchString(new) {
		return false
	}
	return ownerSegRE.ReplaceAllString(new, "u/") == old
}

func (r Intended) matches(ch string, oldFrame, newFrame any, keys []seg, o, n string) bool {
	if ok, _ := path.Match(r.Channel, ch); r.Channel != "" && !ok {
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
