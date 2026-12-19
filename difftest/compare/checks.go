package compare

import (
	"embed"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/mochyai/difftest/scenario"
)

// The Same and Where checks of the Registry entries, the exact values they
// compare that are too long to read inline (files of intended/: what the old
// system recorded or the new server sends), and where each group of the
// entries was decided.

//go:embed intended
var intendedFiles embed.FS

func text(name string) string {
	b, err := intendedFiles.ReadFile("intended/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

var (
	// A leaf as show prints it; json.Marshal escapes < and >.
	placeholderRE = regexp.MustCompile(`^"\\u003cid\d+\\u003e"$`)
	// ownerSegRE is the owner segment the new server adds to an object key; owner ids
	// are 32 lowercase hex digits (identity/app newOwnerID).
	ownerSegRE = regexp.MustCompile(`\bu/[0-9a-f]{32}/`)
)

// tsToken is a normalized time as show prints it.
var tsToken = show("<ts>")

// substantiveEvent reports whether the frame is one the server dates:
// text or reasoning content, a tool call's start or an image.
func substantiveEvent(frame any, _ []seg) bool {
	switch frameType(frame) {
	case "TEXT_MESSAGE_CONTENT", "REASONING_MESSAGE_CONTENT", "TOOL_CALL_START":
		return true
	case "CUSTOM":
		return customName(frame) == "image_content"
	}
	return false
}

func customName(frame any) string {
	m, _ := frame.(map[string]any)
	ev, _ := m["event"].(map[string]any)
	name, _ := ev["name"].(string)
	return name
}

func inCustom(name string) func(any, []seg) bool {
	return func(frame any, _ []seg) bool { return customName(frame) == name }
}

var sha256HexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func sha256Hex(_, n string) bool {
	var s string
	return json.Unmarshal([]byte(n), &s) == nil && sha256HexRE.MatchString(s)
}

// strict decodes s into v, refusing a member v does not name.
func strict(s string, v any) bool {
	d := json.NewDecoder(strings.NewReader(s))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil
}

// contextStateFrame reports whether f is a stream frame holding only a
// context_state event whose value is only an instructions hash.
func contextStateFrame(_, f string) bool {
	var frame struct {
		Event struct {
			Type, Name, Timestamp string
			Value                 map[string]string
		}
		Offset string
	}
	ev := &frame.Event
	return strict(f, &frame) && ev.Type == "CUSTOM" && ev.Name == "context_state" && len(ev.Value) == 1 &&
		sha256HexRE.MatchString(ev.Value["instructions_hash"])
}

// labelExtra reports whether v is what history adds under extra key k for
// the page's labels: the run that answered (an id), the model that spoke
// (every scenario's runs use the deployed scenario.Model), when the
// content was made (normalized times).
func labelExtra(k string, v any) bool {
	switch k {
	case "_reply_run":
		return placeholderRE.MatchString(show(v))
	case "_speaker_model":
		return v == scenario.Model
	case "_content_timing":
		return contentTiming(v)
	}
	return false
}

// contentTiming reports whether v is a message's content timing: a body
// span, tool spans keyed by call id, or both, each span made of times.
func contentTiming(v any) bool {
	m, _ := v.(map[string]any)
	if len(m) == 0 {
		return false
	}
	for k, e := range m {
		switch k {
		case "body":
			if !span(e) {
				return false
			}
		case "tools":
			calls, _ := e.(map[string]any)
			for call, s := range calls {
				if !placeholderRE.MatchString(show(call)) || !span(s) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

func span(v any) bool {
	m, _ := v.(map[string]any)
	for _, k := range []string{"start", "end"} {
		if m[k] != "<ts>" {
			return false
		}
	}
	for k, e := range m {
		if k != "start" && k != "end" && (k != "previous" || e != "<ts>") {
			return false
		}
	}
	return true
}

// labelLeaf is a Same for one label extra the old message did not have.
func labelLeaf(k string) func(o, n string) bool {
	return func(o, n string) bool {
		var v any
		return o == missing && decodeShown(n, &v) && labelExtra(k, v)
	}
}

// labelExtras is a Same for a whole extra the old message did not have:
// one or more label extras and nothing else.
func labelExtras(o, n string) bool {
	var m map[string]any
	if o != missing || !decodeShown(n, &m) || len(m) == 0 {
		return false
	}
	for k, v := range m {
		if !labelExtra(k, v) {
			return false
		}
	}
	return true
}

func decodeShown(s string, v any) bool {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	return d.Decode(v) == nil
}

// jsonFile is the JSON file name of intended/ as show prints it.
func jsonFile(name string) string {
	var v any
	if !decodeShown(text(name), &v) {
		panic("intended: not JSON: " + name)
	}
	return show(v)
}

// The context epoch's note, as the server composes it
// (docs/context-construction.md 3.2): its sections in this order, each at
// most once, then the ambient-context line, in one system-reminder. The
// skills section is the list and guide the old activate_skill description
// carried.
const (
	skillsGuide = "The skills listed above provide specialized instructions for specific tasks.\n" +
		"When a task matches a skill's description, call the activate_skill tool\n" +
		"with the skill's name to load its full instructions.\n" +
		"When a skill references relative paths, resolve them against the skill's\n" +
		"directory and use absolute paths in tool calls."
	cloudSection = "Cloud space: Read, Write, Edit and Glob take a space:/ reference to the user's cloud space; Grep does not."
	monthSection = "Current month/year for time-sensitive web searches: <month>. " +
		"Use this year when searching for recent information, documentation, or current events."
	todoSection = "Task list (update_plan): the user follows your progress on the task list, so keeping it is part of doing the task. " +
		"For every request that edits files or runs more than one command, your VERY FIRST tool call of the turn — even one that only reads or searches — MUST go out in the same message as update_plan({\"todos\": [...]}) with step 1 \"in_progress\" and the rest \"pending\"; skip it only for a single-command answer or pure conversation. " +
		"As each step finishes, send {\"advance\": true} (or {\"done\": [...], \"start\": N}) in the same message as the tool call that starts the next step, and once the final step is verified done, call {\"advance\": true} before writing your closing answer. " +
		"Do not restate the plan as a list in your message."
	ambientLine = "This is ambient context — do not narrate it to the user unless they ask or it is directly relevant to their request."
	emptyNote   = "<system-reminder>\n" + ambientLine + "\n</system-reminder>"
)

var (
	skillsSection = `<available_skills>\n(?:  <skill>\n    <name>[^<\n]+</name>\n    <description>[^<\n]*</description>\n  </skill>\n)+</available_skills>\n\n` +
		regexp.QuoteMeta(skillsGuide)
	skillsSectionRE = regexp.MustCompile("^" + skillsSection + "$")
	epochNoteRE     = regexp.MustCompile("^" + regexp.QuoteMeta("<system-reminder>\n") +
		"(?:" + skillsSection + "\n\n)?" +
		"(?:" + regexp.QuoteMeta(cloudSection) + "\n\n)?" +
		"(?:" + regexp.QuoteMeta(monthSection) + "\n\n)?" +
		"(?:" + regexp.QuoteMeta(todoSection) + "\n\n)?" +
		regexp.QuoteMeta(ambientLine+"\n</system-reminder>") + "$")
)

// epochNote reports whether n is the user message holding the context
// snapshot with at least one environment section.
func epochNote(_, n string) bool {
	var m struct{ Role, Text string }
	return strict(n, &m) && m.Role == "user" && m.Text != emptyNote && epochNoteRE.MatchString(m.Text)
}

// skillsMoved is a Same for activate_skill's description: the old one is
// its first line and the skills section, the new one names the context.
func skillsMoved(o, n string) bool {
	var ov string
	if json.Unmarshal([]byte(o), &ov) != nil {
		return false
	}
	block, ok := strings.CutPrefix(ov, "Load the full instructions for a skill.\n\n")
	return ok && skillsSectionRE.MatchString(block) &&
		n == show("Load the full instructions for a skill by name. See the available skills listed in the conversation context.")
}

// skillNames is a Same for activate_skill's name enum the new server no
// longer has: the old one listed the skills by name.
func skillNames(o, n string) bool {
	var names []string
	if n != missing || json.Unmarshal([]byte(o), &names) != nil || len(names) == 0 {
		return false
	}
	for _, s := range names {
		if s == "" {
			return false
		}
	}
	return true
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

// sameCause reports whether old and new are one cause behind the old and
// the new prefix.
func sameCause(oldPrefix, newPrefix string) func(o, n string) bool {
	return func(o, n string) bool {
		var ov, nv string
		if json.Unmarshal([]byte(o), &ov) != nil || json.Unmarshal([]byte(n), &nv) != nil {
			return false
		}
		oc, ok1 := strings.CutPrefix(ov, oldPrefix)
		nc, ok2 := strings.CutPrefix(nv, newPrefix)
		return ok1 && ok2 && oc == nc
	}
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

// Where each group of entries was decided.
const (
	decidedLabels      = "chat labels (web/docs/behavior/chat-labels.md)"
	decidedContext     = "context construction (docs/decisions.md 上下文构建读写分离; docs/context-construction.md)"
	decidedCitations   = "search citations (docs/knowledge/agent-tools-reference.md 搜索来源引用)"
	decidedEnvironment = "default environment (docs/default-environment.md)"
	decidedSessions    = "sessions (docs/decisions.md 会话发现、投递与读取; docs/subagent-input.md)"
	decidedReports     = "sub-agent reports (docs/decisions.md 子代理以会话保留来源; docs/subagent-lifecycle.md)"
	decidedToolBarrier = "call-order write-serial barrier (docs/decisions.md 同轮工具调用按顺序写串行屏障调度)"
	decidedTodo        = "TodoWrite incremental harness (docs/architecture/03-context-13-tools.md)"
)

const oldTodoResultText = "Todos have been modified successfully. Ensure that you continue to use the todo list to track your progress. Please proceed with the current tasks if applicable"

var newTodoResultRE = regexp.MustCompile(`^(?:` +
	`Plan cleared\.` +
	`|Plan completed \(1 step\)\. Write your closing response to the user now\.` +
	`|All [1-9]\d* steps completed\. Write your closing response to the user now\.` +
	`|Plan shown \([1-9]\d* steps?(?:; active: #[1-9]\d* [^\n]+)?\)\.` +
	`|(?:Step #[1-9]\d*|Steps #[1-9]\d*(?:, #[1-9]\d*)+) completed(?:; now on #[1-9]\d*: [^\n]+| \(\d+ pending\))\.` +
	`|Now on #[1-9]\d*: [^\n]+\.` +
	`)$`)

// todoResultText reports whether old is the legacy TodoWrite confirmation
// string and new is a formatted TodoWrite transition summary.
func todoResultText(o, n string) bool {
	var ov, nv string
	if json.Unmarshal([]byte(o), &ov) != nil || json.Unmarshal([]byte(n), &nv) != nil {
		return false
	}
	return ov == oldTodoResultText && newTodoResultRE.MatchString(nv)
}

// todoResultMetadataFrame reports whether f is a stream frame holding only a
// tool_result_metadata event carrying a todo snapshot and a placeholder
// tool_call_id.
func todoResultMetadataFrame(_, f string) bool {
	var frame struct {
		Event struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			Timestamp string `json:"timestamp"`
			Value     struct {
				ToolCallID string `json:"tool_call_id"`
				Todo       *struct {
					Action string `json:"action"`
					Todos  []struct {
						Content string `json:"content"`
						Status  string `json:"status"`
					} `json:"todos"`
					Active *struct {
						Step    int    `json:"step"`
						Content string `json:"content"`
					} `json:"active"`
					Started *struct {
						Step    int    `json:"step"`
						Content string `json:"content"`
					} `json:"started"`
					Completed []struct {
						Step    int    `json:"step"`
						Content string `json:"content"`
					} `json:"completed"`
				} `json:"todo"`
			} `json:"value"`
		} `json:"event"`
		Offset string `json:"offset"`
	}
	ev := &frame.Event
	if !strict(f, &frame) || ev.Type != "CUSTOM" || ev.Name != "tool_result_metadata" || ev.Timestamp != "<ts>" {
		return false
	}
	if !placeholderRE.MatchString(show(ev.Value.ToolCallID)) || ev.Value.Todo == nil || ev.Value.Todo.Todos == nil {
		return false
	}
	switch ev.Value.Todo.Action {
	case "init", "replace", "advance", "update", "complete", "clear":
	default:
		return false
	}
	for _, it := range ev.Value.Todo.Todos {
		if it.Content == "" {
			return false
		}
		switch it.Status {
		case "pending", "in_progress", "completed":
		default:
			return false
		}
	}
	if a := ev.Value.Todo.Active; a != nil && (a.Step < 1 || a.Content == "") {
		return false
	}
	if s := ev.Value.Todo.Started; s != nil && (s.Step < 1 || s.Content == "") {
		return false
	}
	for _, c := range ev.Value.Todo.Completed {
		if c.Step < 1 || c.Content == "" {
			return false
		}
	}
	return true
}

// atHead reports whether the element at keys of frame is the first of its
// list.
func atHead(_ any, keys []seg) bool {
	return keys[len(keys)-1].idx == 0
}

// onlyOldEveryRunTools reports whether oldFrame's tools.defs held solely the
// three legacy EveryRun tools (TaskStop, write_stdin, AskUserQuestion) and the
// leaf under comparison is one of them.
func onlyOldEveryRunTools(oldFrame any, keys []seg) bool {
	if len(keys) != 3 || keys[0].key != "tools" || keys[1].key != "defs" {
		return false
	}
	m, _ := oldFrame.(map[string]any)
	tools, _ := m["tools"].(map[string]any)
	defs, _ := tools["defs"].(map[string]any)
	if len(defs) == 0 || len(defs) > 3 {
		return false
	}
	for name := range defs {
		switch name {
		case "TaskStop", "write_stdin", "AskUserQuestion":
		default:
			return false
		}
	}
	_, ok := defs[keys[2].key]
	return ok
}
