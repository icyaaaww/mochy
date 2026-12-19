package compare

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// applied runs the registry over two transcripts given as JSON and checks
// how many leaves or elements it set back and what is still reported.
func applied(t *testing.T, registry []Intended, old, new string, marked int, want ...string) []Applied {
	t.Helper()
	o, n, got := ApplyIntended(registry, decodeTranscript(t, old), decodeTranscript(t, new))
	if len(got) != marked {
		t.Errorf("marked %d (%v), want %d", len(got), got, marked)
	}
	assertDiffs(t, Transcripts(o, n), want)
	return got
}

func chat(frames ...string) string { return `{"streams":{"chat":[` + strings.Join(frames, ",") + `]}}` }

func custom(name, value string) string {
	return `{"event":{"type":"CUSTOM","name":"` + name + `","timestamp":"<ts>","value":` + value + `},"offset":"7"}`
}

const hashValue = `{"instructions_hash":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}`

// A frame only the new server sends is taken out, so the frames after it
// line up; one the rule does not accept stays and shifts them.
func TestContextStateFrameIsTakenOut(t *testing.T) {
	text := `{"event":{"type":"TEXT_MESSAGE_CONTENT","messageId":"<id1>","delta":"hi"}}`
	end := `{"event":{"type":"RUN_FINISHED"}}`
	old := chat(text, end)
	got := applied(t, Registry, old, chat(custom("context_state", hashValue), text, end), 1)
	if len(got) == 1 && (got[0].Rule.ID != "context-state-event" || got[0].Channel != "streams/chat" || got[0].Index != 0 || got[0].Path != "") {
		t.Errorf("applied %+v", got[0])
	}
	for name, frame := range map[string]string{
		"another member": custom("context_state", `{"instructions_hash":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","x":1}`),
		"not a hash":     custom("context_state", `{"instructions_hash":"be concise"}`),
		"another name":   custom("context_epoch", hashValue),
	} {
		t.Run(name, func(t *testing.T) {
			o, n, marked := ApplyIntended(Registry, decodeTranscript(t, old), decodeTranscript(t, chat(frame, text, end)))
			if len(marked) != 0 || len(Transcripts(o, n)) == 0 {
				t.Errorf("marked %v, diffs %v", marked, Transcripts(o, n))
			}
		})
	}
	// The rule is for streams: the same frame elsewhere is reported.
	stray := decodeTranscript(t, `{"x":`+custom("context_state", hashValue)+`}`)["x"]
	applied(t, Registry, `{"http":[{"status":200}]}`, `{"http":[{"status":200},`+custom("context_state", hashValue)+`]}`, 0,
		`http[1] : old <missing>, new `+show(stray))
}

// A second context_state on one stream is not taken out: only the first
// one the rule accepts is.
func TestSecondContextStateIsReported(t *testing.T) {
	end := `{"event":{"type":"RUN_FINISHED"}}`
	o, n, marked := ApplyIntended(Registry, decodeTranscript(t, chat(end)),
		decodeTranscript(t, chat(custom("context_state", hashValue), custom("context_state", hashValue), end)))
	if len(marked) != 1 || len(Transcripts(o, n)) == 0 {
		t.Errorf("marked %v, diffs %v", marked, Transcripts(o, n))
	}
}

// Taking an element out renumbers the ids after it, so an id only the
// inserted element had shifts nothing.
func TestInsertionRenumbersIDs(t *testing.T) {
	rule := []Intended{{ID: "x", Decision: "test", Channel: "streams/*", Type: "CUSTOM", Old: missing, New: "an x",
		Same: func(_, n string) bool { return strings.Contains(n, `"name":"x"`) }}}
	msg := func(id string) string { return `{"event":{"type":"TEXT_MESSAGE_START","messageId":"` + id + `"}}` }
	applied(t, rule, chat(msg("<id1>")), chat(custom("x", `{"run":"<id1>"}`), msg("<id2>")), 1)
}

func requests(messages ...string) string {
	return `{"upstream":{"main":[{"lane":"main","messages":[` + strings.Join(messages, ",") + `]}]}}`
}

func note(body string) string {
	return show(map[string]string{"role": "user", "text": "<system-reminder>\n" + body + "\n\n" + ambientLine + "\n</system-reminder>"})
}

const skillsBlock = "<available_skills>\n  <skill>\n    <name>alpha</name>\n    <description>Reviews &amp; tests.</description>\n  </skill>\n</available_skills>\n\n" + skillsGuide

// The context snapshot is taken out of a request's messages when it is the
// sections the server composes, in its order, at the head of the
// conversation; any other note stays.
func TestEpochNote(t *testing.T) {
	first, reply := `{"role":"user","text":"hi"}`, `{"role":"assistant","text":"hello"}`
	old := requests(first, reply)
	for _, body := range []string{
		cloudSection,
		skillsBlock + "\n\n" + cloudSection + "\n\n" + monthSection,
		monthSection,
		todoSection,
		cloudSection + "\n\n" + todoSection,
		skillsBlock + "\n\n" + cloudSection + "\n\n" + monthSection + "\n\n" + todoSection,
	} {
		applied(t, Registry, old, requests(note(body), first, reply), 1)
	}
	badSkill := strings.Replace(skillsBlock, "    <name>alpha</name>\n", "", 1)
	for name, n := range map[string]string{
		"an unknown section":    note(cloudSection + "\n\nSaved agents: a1"),
		"sections out of order": note(cloudSection + "\n\n" + skillsBlock),
		"todo before month":     note(todoSection + "\n\n" + monthSection),
		"todo before cloud":     note(todoSection + "\n\n" + cloudSection),
		"todo twice":            note(todoSection + "\n\n" + todoSection),
		"edited todo section":   note(todoSection + " Extra."),
		"memory":                note(cloudSection + "\n\n- prefers tabs"),
		"a section twice":       note(cloudSection + "\n\n" + cloudSection),
		"no section":            note(""),
		"a skill without name":  note(badSkill),
		"no ambient line":       show(map[string]string{"role": "user", "text": "<system-reminder>\n" + cloudSection + "\n</system-reminder>"}),
		"from the assistant":    strings.Replace(note(cloudSection), `"role":"user"`, `"role":"assistant"`, 1),
		"another member":        strings.Replace(note(cloudSection), `{"role"`, `{"name":"x","role"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			o, nn, marked := ApplyIntended(Registry, decodeTranscript(t, old), decodeTranscript(t, requests(n, first, reply)))
			if len(marked) != 0 || len(Transcripts(o, nn)) == 0 {
				t.Errorf("marked %v, diffs %v", marked, Transcripts(o, nn))
			}
		})
	}
	// Only the head of the conversation holds the snapshot: one after the
	// user message, or a second one, stays.
	cloud := note(cloudSection)
	for name, tt := range map[string]struct {
		messages []string
		marked   int
	}{
		"after the user message": {[]string{first, cloud, reply}, 0},
		"after the reply":        {[]string{first, reply, cloud}, 0},
		"twice":                  {[]string{cloud, cloud, first, reply}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			o, nn, marked := ApplyIntended(Registry, decodeTranscript(t, old), decodeTranscript(t, requests(tt.messages...)))
			if len(marked) != tt.marked || len(Transcripts(o, nn)) == 0 {
				t.Errorf("marked %v, diffs %v", marked, Transcripts(o, nn))
			}
		})
	}
}

// The skills moved from activate_skill into the note: the old description
// is its first line and the skills section, the new one points at the
// context, and the name enum is gone.
func TestSkillsMovedToTheContext(t *testing.T) {
	decided := "Load the full instructions for a skill by name. See the available skills listed in the conversation context."
	oldDesc := "Load the full instructions for a skill.\n\n" + skillsBlock
	params := func(enum bool) map[string]any {
		name := map[string]any{"type": "string"}
		if enum {
			name["enum"] = []any{"alpha"}
		}
		return map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"name": name}}
	}
	skill := func(desc string, enum bool) []def {
		return []def{{name: "activate_skill", desc: desc, params: params(enum)}}
	}
	o, n := PairTools(upstreamTools(t, skill(oldDesc, true)), upstreamTools(t, skill(decided, false)))
	o, n, marked := ApplyIntended(Registry, o, n)
	if len(marked) != 2 {
		t.Errorf("marked %d, want 2", len(marked))
	}
	assertDiffs(t, Transcripts(o, n), nil)
	for name, pair := range map[string][2]string{
		"other new text":      {oldDesc, decided + " More."},
		"old without skills":  {"Load the full instructions for a skill.", decided},
		"old with a bad list": {"Load the full instructions for a skill.\n\n<available_skills>\n</available_skills>\n\n" + skillsGuide, decided},
	} {
		o, n := PairTools(upstreamTools(t, skill(pair[0], false)), upstreamTools(t, skill(pair[1], false)))
		if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 0 || len(Transcripts(o, n)) != 1 {
			t.Errorf("%s: marked %v, diffs %v", name, marked, Transcripts(o, n))
		}
	}
}

// A content time is set back only on the frames the server dates, and only
// as a normalized time.
func TestContentTimesOnSubstantiveFrames(t *testing.T) {
	frame := func(typ, extra string) string {
		return `{"event":{"type":"` + typ + `","messageId":"<id1>"` + extra + `}}`
	}
	at := `,"contentAt":"<ts>","previousContentAt":"<ts>"`
	for _, typ := range []string{"TEXT_MESSAGE_CONTENT", "REASONING_MESSAGE_CONTENT", "TOOL_CALL_START"} {
		applied(t, Registry, chat(frame(typ, "")), chat(frame(typ, at)), 2)
	}
	image := func(extra string) string {
		return `{"event":{"type":"CUSTOM","name":"image_content","value":{}` + extra + `}}`
	}
	applied(t, Registry, chat(image("")), chat(image(at)), 2)
	applied(t, Registry, chat(frame("TEXT_MESSAGE_END", "")), chat(frame("TEXT_MESSAGE_END", `,"contentAt":"<ts>"`)), 0,
		`streams/chat[0] event.contentAt: old <missing>, new `+tsToken)
	applied(t, Registry, chat(frame("TEXT_MESSAGE_CONTENT", "")), chat(frame("TEXT_MESSAGE_CONTENT", `,"contentAt":1795883109993`)), 0,
		`streams/chat[0] event.contentAt: old <missing>, new 1795883109993`)
	delivered := func(v string) string { return custom("inbox_delivered", v) }
	applied(t, Registry, chat(delivered(`{"inbox_id":1}`)), chat(delivered(`{"inbox_id":1,"content_at":"<ts>"}`)), 1)
	applied(t, Registry, chat(custom("inbox_withdrawn", `{"inbox_id":1}`)), chat(custom("inbox_withdrawn", `{"inbox_id":1,"content_at":"<ts>"}`)), 0,
		`streams/chat[0] event.value.content_at: old <missing>, new `+tsToken)
}

// History adds the run that answered, the model that spoke and the content
// times; anything else under extra, or a raw value, is reported.
func TestHistoryLabelExtras(t *testing.T) {
	msg := func(extra string) string {
		if extra == "" {
			return `{"http":[{"body":{"messages":[{"role":"assistant","id":"<id1>"}]}}]}`
		}
		return `{"http":[{"body":{"messages":[{"role":"assistant","id":"<id1>","extra":` + extra + `}]}}]}`
	}
	timing := `{"body":{"start":"<ts>","end":"<ts>","previous":"<ts>"},"tools":{"<id3>":{"start":"<ts>","end":"<ts>"}}}`
	applied(t, Registry, msg(""), msg(`{"_reply_run":"<id2>","_speaker_model":"difftest-model","_content_timing":`+timing+`}`), 1)
	applied(t, Registry, msg(`{"k":1}`), msg(`{"k":1,"_reply_run":"<id2>","_speaker_model":"difftest-model","_content_timing":`+timing+`}`), 3)
	for name, extra := range map[string]string{
		"a raw run id":        `{"_reply_run":"x942beaa371f3b487937a0acb8147f4c3"}`,
		"raw times":           `{"_content_timing":{"body":{"start":1795883109993,"end":1795883109993}}}`,
		"a raw call id":       `{"_content_timing":{"tools":{"call_1":{"start":"<ts>","end":"<ts>"}}}}`,
		"no model name":       `{"_speaker_model":""}`,
		"another model":       `{"_speaker_model":"other-model"}`,
		"another extra":       `{"_reply_run":"<id2>","_display":"x"}`,
		"another span member": `{"_content_timing":{"body":{"start":"<ts>","end":"<ts>","at":"<ts>"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			o, n, marked := ApplyIntended(Registry, decodeTranscript(t, msg("")), decodeTranscript(t, msg(extra)))
			if len(marked) != 0 || len(Transcripts(o, n)) != 1 {
				t.Errorf("marked %v, diffs %v", marked, Transcripts(o, n))
			}
		})
	}
	body := func(hash string) string { return `{"http":[{"body":{` + hash + `"messages":[]}}]}` }
	applied(t, Registry, body(""), body(`"instructions_hash":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",`), 1)
	applied(t, Registry, body(""), body(`"instructions_hash":"be concise",`), 0, `http[0] body.instructions_hash: old <missing>, new "be concise"`)
}

// The session tools are the recorded definitions, and Agent's title is
// required; any other definition or required member is reported.
func TestSessionTools(t *testing.T) {
	var send map[string]any
	if err := json.Unmarshal([]byte(text("sendmessage.json")), &send); err != nil {
		t.Fatal(err)
	}
	tools := func(withSend bool, required ...any) string {
		ts := []any{map[string]any{"name": "Agent", "parameters": map[string]any{"type": "object", "required": required}}}
		if withSend {
			ts = append(ts, send)
		}
		raw, _ := json.Marshal(map[string]any{"upstream": map[string]any{"main": []any{map[string]any{"lane": "main", "tools": ts}}}})
		return string(raw)
	}
	pair := func(old, new string) (map[string]any, map[string]any) {
		return PairTools(decodeTranscript(t, old), decodeTranscript(t, new))
	}
	o, n := pair(tools(false, "prompt"), tools(true, "description", "prompt"))
	if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 2 || len(Transcripts(o, n)) != 0 {
		t.Errorf("marked %v, diffs %v", marked, Transcripts(o, n))
	}
	o, n = pair(tools(false, "prompt"), tools(false, "title", "prompt"))
	if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 0 || len(Transcripts(o, n)) != 1 {
		t.Errorf("another required member: marked %v, diffs %v", marked, Transcripts(o, n))
	}
	send["description"] = "Send a message."
	o, n = pair(tools(false, "prompt"), tools(true, "prompt"))
	if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 0 || len(Transcripts(o, n)) != 1 {
		t.Errorf("another SendMessage: marked %v, diffs %v", marked, Transcripts(o, n))
	}
}

// A sub-agent's note loses only the separate-environment sentence.
func TestSubagentNoteEnvironment(t *testing.T) {
	const head = "<subagent-context>\nParent environment: <id1>."
	const separate = " Your environment is separate; to work on the parent's files, call query_environments with scope=all and then use_environment."
	msg := func(s string) string { return requests(show(map[string]string{"role": "user", "text": s})) }
	applied(t, Registry, msg(head+separate+"\n</subagent-context>"), msg(head+"\n</subagent-context>"), 1)
	applied(t, Registry, msg(head+separate+"\n</subagent-context>"), msg(head+" Same.\n</subagent-context>"), 0,
		`upstream/main[0] messages[0].text: old `+show(head+separate+"\n</subagent-context>")+`, new `+show(head+" Same.\n</subagent-context>"))
}

// cloud_pull and cloud_push descriptions change only the size-only clause to
// size and SHA-256 content hash.
func TestCloudSyncDescriptions(t *testing.T) {
	cases := []struct {
		tool, oldClause, newClause string
	}{
		{
			"cloud_pull",
			"skips files with matching size (size-only diff, not content hash — files changed without size change will not be re-synced)",
			"skips files with matching size and SHA-256 content hash",
		},
		{
			"cloud_push",
			"skips files with matching size (size-only diff, not content hash)",
			"skips files with matching size and SHA-256 content hash",
		},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			o, n := PairTools(
				upstreamTools(t, []def{{name: tc.tool, desc: "Incremental: " + tc.oldClause + "."}}),
				upstreamTools(t, []def{{name: tc.tool, desc: "Incremental: " + tc.newClause + "."}}),
			)
			if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 1 || len(Transcripts(o, n)) != 0 {
				t.Errorf("exact edit: marked %v, diffs %v", marked, Transcripts(o, n))
			}
			o, n = PairTools(
				upstreamTools(t, []def{{name: tc.tool, desc: "Incremental: " + tc.oldClause + "."}}),
				upstreamTools(t, []def{{name: tc.tool, desc: "Incremental: " + tc.newClause + " (extra)."}}),
			)
			if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 0 || len(Transcripts(o, n)) != 1 {
				t.Errorf("extra edit: marked %v, diffs %v", marked, Transcripts(o, n))
			}
		})
	}
}

// exec_command's yield_time_ms description changes only its default and upper bound.
func TestExecCommandYieldBoundsDescription(t *testing.T) {
	wrap := func(desc string) map[string]any {
		raw, _ := json.Marshal(map[string]any{
			"upstream": map[string]any{
				"main": []any{map[string]any{
					"lane": "main",
					"tools": []any{map[string]any{
						"name": "exec_command",
						"parameters": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"yield_time_ms": map[string]any{"type": "integer", "description": desc},
							},
						},
					}},
				}},
			},
		})
		return decodeTranscript(t, string(raw))
	}
	const (
		oldDesc = "How long to wait for output before yielding. Defaults to 10000 ms; bounded to 250-30000 ms. Timing has some overhead: to wait for a command to finish, set it a little longer than you expect the command to take."
		newDesc = "How long to wait for output before yielding. Defaults to 120000 ms; bounded to 250-600000 ms. Timing has some overhead: to wait for a command to finish, set it a little longer than you expect the command to take."
	)
	o, n := PairTools(wrap(oldDesc), wrap(newDesc))
	if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 1 || len(Transcripts(o, n)) != 0 {
		t.Errorf("exact edit: marked %v, diffs %v", marked, Transcripts(o, n))
	}
	o, n = PairTools(wrap(oldDesc), wrap(newDesc+" Extra."))
	if o, n, marked := ApplyIntended(Registry, o, n); len(marked) != 0 || len(Transcripts(o, n)) != 1 {
		t.Errorf("extra edit: marked %v, diffs %v", marked, Transcripts(o, n))
	}
}

func newTodoWriteDef() map[string]any {
	return map[string]any{
		"name":        "update_plan",
		"description": text("todowrite-description.new.txt"),
		"parameters": map[string]any{
			"additionalProperties": false,
			"type":                 "object",
			"properties": map[string]any{
				"todos": map[string]any{
					"description": "Full task list to initialize, replace, or clear (pass [] to clear). Mutually exclusive with advance, done, and start.",
					"type":        "array",
					"items": map[string]any{
						"additionalProperties": false,
						"type":                 "object",
						"required":             []any{"content", "status"},
						"properties": map[string]any{
							"content": map[string]any{
								"description": "Short step description (at most ~7 words, no leading numbering)",
								"type":        "string",
							},
							"status": map[string]any{
								"description": "Current step state",
								"enum":        []any{"pending", "in_progress", "completed"},
								"type":        "string",
							},
						},
					},
				},
				"advance": map[string]any{
					"description": "Complete the current in_progress step and start the next pending step. Mutually exclusive with todos, done, and start.",
					"type":        "boolean",
				},
				"done": map[string]any{
					"description": "1-based step numbers to mark completed. Mutually exclusive with todos and advance.",
					"items":       map[string]any{"type": "integer"},
					"type":        "array",
				},
				"start": map[string]any{
					"description": "1-based step number to mark in_progress, suspending any other active step. Mutually exclusive with todos and advance.",
					"type":        "integer",
				},
			},
		},
	}
}

func loadGoldenTranscript(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile("../testdata/golden/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Transcript map[string]any `json:"transcript"`
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	return doc.Transcript
}

// upgradeTodoTranscript transforms a golden transcript to simulate the new
// server's TodoWrite schema, epoch note, result text, and tool_result_metadata
// frame on every stream and upstream request.
func upgradeTodoTranscript(t *testing.T, old map[string]any, resultText, itemContent string) map[string]any {
	t.Helper()
	got, _ := clone(old).(map[string]any)
	epochMsg := map[string]any{
		"role": "user",
		"text": "<system-reminder>\n" + todoSection + "\n\n" + ambientLine + "\n</system-reminder>",
	}
	if up, ok := got["upstream"].(map[string]any); ok {
		for _, v := range up {
			reqs, _ := v.([]any)
			for _, rawReq := range reqs {
				req, _ := rawReq.(map[string]any)
				if tools, ok := req["tools"].([]any); ok {
					for i, rawTool := range tools {
						tm, _ := rawTool.(map[string]any)
						if tm["name"] == "TodoWrite" {
							tools[i] = newTodoWriteDef()
						}
					}
				}
				if msgs, ok := req["messages"].([]any); ok {
					for _, rawMsg := range msgs {
						mm, _ := rawMsg.(map[string]any)
						if calls, ok := mm["tool_calls"].([]any); ok {
							for _, raw := range calls {
								if c, ok := raw.(map[string]any); ok && c["Name"] == "TodoWrite" {
									c["Name"] = "update_plan"
								}
							}
						}
						if mm["role"] == "tool" && mm["text"] == oldTodoResultText {
							mm["text"] = resultText
						}
					}
					req["messages"] = append([]any{clone(epochMsg)}, msgs...)
				}
			}
		}
	}
	if streams, ok := got["streams"].(map[string]any); ok {
		for name, v := range streams {
			frames, _ := v.([]any)
			var out []any
			for _, rawFrame := range frames {
				fm, _ := rawFrame.(map[string]any)
				ev, _ := fm["event"].(map[string]any)
				if ev["type"] == "TOOL_CALL_START" && ev["toolCallName"] == "TodoWrite" {
					ev["toolCallName"] = "update_plan"
				}
				if ev["type"] == "TOOL_CALL_RESULT" && ev["content"] == oldTodoResultText {
					ev["content"] = resultText
					out = append(out, fm)
					meta := map[string]any{
						"event": map[string]any{
							"type":      "CUSTOM",
							"name":      "tool_result_metadata",
							"timestamp": "<ts>",
							"value": map[string]any{
								"tool_call_id": ev["toolCallId"],
								"todo": map[string]any{
									"action": "init",
									"todos": []any{
										map[string]any{"content": itemContent, "status": "in_progress"},
									},
									"active":  map[string]any{"step": json.Number("1"), "content": itemContent},
									"started": map[string]any{"step": json.Number("1"), "content": itemContent},
								},
							},
						},
						"offset": "1000000099",
					}
					out = append(out, meta)
					continue
				}
				out = append(out, fm)
			}
			streams[name] = out
		}
	}
	return got
}

func TestTodoWriteIntendedAgainstS7AndS9Goldens(t *testing.T) {
	for _, tc := range []struct {
		golden      string
		resultText  string
		itemContent string
	}{
		{"s7-queue-while-busy", "Plan shown (1 step; active: #1 Write tests).", "Write tests"},
		{"s9-resume-dropped", "Plan shown (1 step; active: #1 Reply).", "Reply"},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			old := loadGoldenTranscript(t, tc.golden)
			got := upgradeTodoTranscript(t, old, tc.resultText, tc.itemContent)
			o, n := PairTools(old, got)
			o, n, marked := ApplyIntended(Registry, o, n)
			if len(marked) == 0 {
				t.Fatal("expected TodoWrite intended rules to apply")
			}
			if diffs := Relational(o, n); len(diffs) != 0 {
				t.Fatalf("unexpected diffs after ApplyIntended:\n%s", Report(diffs))
			}
		})
	}

	t.Run("negative schema and metadata regressions fail", func(t *testing.T) {
		old := loadGoldenTranscript(t, "s7-queue-while-busy")

		// Leaving activeForm in todos.items.required must be reported.
		badReq := upgradeTodoTranscript(t, old, "Plan shown (1 step; active: #1 Write tests).", "Write tests")
		reqs := badReq["upstream"].(map[string]any)["main"].([]any)
		for _, rawTool := range reqs[0].(map[string]any)["tools"].([]any) {
			tm := rawTool.(map[string]any)
			if tm["name"] == "update_plan" {
				items := tm["parameters"].(map[string]any)["properties"].(map[string]any)["todos"].(map[string]any)["items"].(map[string]any)
				items["required"] = []any{"activeForm", "content", "status"}
			}
		}
		o, n := PairTools(old, badReq)
		o, n, _ = ApplyIntended(Registry, o, n)
		if diffs := Relational(o, n); len(diffs) == 0 {
			t.Fatal("regression keeping activeForm in required was not reported")
		}

		// Dropping status too from todos.items.required must be reported.
		badShrink := upgradeTodoTranscript(t, old, "Plan shown (1 step; active: #1 Write tests).", "Write tests")
		reqs = badShrink["upstream"].(map[string]any)["main"].([]any)
		for _, rawTool := range reqs[0].(map[string]any)["tools"].([]any) {
			tm := rawTool.(map[string]any)
			if tm["name"] == "update_plan" {
				items := tm["parameters"].(map[string]any)["properties"].(map[string]any)["todos"].(map[string]any)["items"].(map[string]any)
				items["required"] = []any{"content"}
			}
		}
		o, n = PairTools(old, badShrink)
		o, n, _ = ApplyIntended(Registry, o, n)
		if diffs := Relational(o, n); len(diffs) == 0 {
			t.Fatal("regression dropping status from required was not reported")
		}

		// Arbitrary result text must not match todoResultText.
		badText := upgradeTodoTranscript(t, old, "Something unexpected happened.", "Write tests")
		o, n = PairTools(old, badText)
		o, n, _ = ApplyIntended(Registry, o, n)
		if diffs := Relational(o, n); len(diffs) == 0 {
			t.Fatal("unexpected TodoWrite result text was not reported")
		}

		// Extra field in tool_result_metadata must not be dropped.
		badMeta := upgradeTodoTranscript(t, old, "Plan shown (1 step; active: #1 Write tests).", "Write tests")
		frames := badMeta["streams"].(map[string]any)["chat"].([]any)
		for _, rawFrame := range frames {
			ev := rawFrame.(map[string]any)["event"].(map[string]any)
			if ev["type"] == "CUSTOM" && ev["name"] == "tool_result_metadata" {
				ev["value"].(map[string]any)["unexpected"] = true
			}
		}
		o, n = PairTools(old, badMeta)
		o, n, _ = ApplyIntended(Registry, o, n)
		if diffs := Relational(o, n); len(diffs) == 0 {
			t.Fatal("tool_result_metadata with unknown field was not reported")
		}

		// Invalid started step (< 1) in tool_result_metadata must not be dropped.
		badStarted := upgradeTodoTranscript(t, old, "Plan shown (1 step; active: #1 Write tests).", "Write tests")
		frames = badStarted["streams"].(map[string]any)["chat"].([]any)
		for _, rawFrame := range frames {
			ev := rawFrame.(map[string]any)["event"].(map[string]any)
			if ev["type"] == "CUSTOM" && ev["name"] == "tool_result_metadata" {
				ev["value"].(map[string]any)["todo"].(map[string]any)["started"] = map[string]any{"step": json.Number("0"), "content": "Write tests"}
			}
		}
		o, n = PairTools(old, badStarted)
		o, n, _ = ApplyIntended(Registry, o, n)
		if diffs := Relational(o, n); len(diffs) == 0 {
			t.Fatal("tool_result_metadata with invalid started.step was not reported")
		}
	})
}
