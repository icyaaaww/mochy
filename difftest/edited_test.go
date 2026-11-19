package difftest

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/difftest/compare"
	"github.com/mochyai/difftest/norm"
)

// httpFrame is the body of a golden's HTTP frame recorded by step.
func httpFrame(t *testing.T, tr map[string]any, step string) map[string]any {
	t.Helper()
	for _, h := range tr["http"].([]any) {
		if f := h.(map[string]any); f["step"] == step {
			return f
		}
	}
	t.Fatalf("no http step %q", step)
	return nil
}

func firstTree(body any) map[string]any {
	for _, a := range body.(map[string]any)["activities"].(map[string]any) {
		return a.(map[string]any)
	}
	return nil
}

// Each edit breaks a rule a phase 3 golden claims; compare must report it,
// both on the golden as is and after the golden is normalized again.
func TestEditedGoldensAreReported(t *testing.T) {
	tests := []struct {
		name, scenario string
		edit           func(t *testing.T, tr map[string]any)
	}{
		{"activity version decreases", "s10-session-list", func(t *testing.T, tr map[string]any) {
			frames := tr["streams"].(map[string]any)["activity"].([]any)
			last := frames[len(frames)-1].(map[string]any)["event"]
			firstTree(last)["version"] = json.Number("1")
		}},
		{"parent_id points at another message", "s12-regenerate", func(t *testing.T, tr map[string]any) {
			msgs := httpFrame(t, tr, "regenerated")["body"].(map[string]any)["messages"].([]any)
			reply := msgs[1].(map[string]any)
			reply["parent_id"] = reply["id"]
		}},
		{"image mime type changes", "s15-image-message", func(t *testing.T, tr map[string]any) {
			raw, _ := json.Marshal(httpFrame(t, tr, "history")["body"])
			edited := strings.Replace(string(raw), `"mime_type":"image/png"`, `"mime_type":"image/jpeg"`, 1)
			if edited == string(raw) {
				t.Fatal("no image mime type in the history")
			}
			var body any
			d := json.NewDecoder(strings.NewReader(edited))
			d.UseNumber()
			if err := d.Decode(&body); err != nil {
				t.Fatal(err)
			}
			httpFrame(t, tr, "history")["body"] = body
		}},
		{"repeat delete succeeds", "s11-delete-branch", func(t *testing.T, tr map[string]any) {
			httpFrame(t, tr, "delete doomed again")["status"] = json.Number("200")
		}},
		{"regenerate sends a second user message", "s12-regenerate", func(t *testing.T, tr map[string]any) {
			reqs := tr["upstream"].(map[string]any)["regen"].([]any)
			req := reqs[1].(map[string]any)
			msgs := req["messages"].([]any)
			req["messages"] = append(msgs, map[string]any{"role": "user", "text": "Explain the cache layer [[lane:regen]]"})
		}},
		{"the model is offered the tools by name", "s7-queue-while-busy", func(t *testing.T, tr map[string]any) {
			tools := upstreamTools(t, tr, "main", 0)
			slices.SortFunc(tools, func(a, b any) int {
				return strings.Compare(a.(map[string]any)["name"].(string), b.(map[string]any)["name"].(string))
			})
		}},
		{"a tool's parameter description changes", "s8-ask-answer", func(t *testing.T, tr map[string]any) {
			tool := upstreamTools(t, tr, "main", 0)[0].(map[string]any)
			props := tool["parameters"].(map[string]any)["properties"].(map[string]any)
			for _, p := range props {
				p.(map[string]any)["description"] = "edited"
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := readGolden(t, tt.scenario).Transcript
			edited := readGolden(t, tt.scenario).Transcript
			tt.edit(t, edited)
			if diffs := compare.Transcripts(want, edited); len(diffs) == 0 {
				t.Error("the edited golden compares equal")
			}
			if diffs := compare.Transcripts(norm.Transcript(want), norm.Transcript(edited)); len(diffs) == 0 {
				t.Error("the edited golden compares equal once normalized again")
			}
		})
	}
}

// upstreamTools is the tool list of upstream request n of lane.
func upstreamTools(t *testing.T, tr map[string]any, lane string, n int) []any {
	t.Helper()
	tools, _ := tr["upstream"].(map[string]any)[lane].([]any)[n].(map[string]any)["tools"].([]any)
	if len(tools) == 0 {
		t.Fatalf("upstream %s[%d] offers no tools", lane, n)
	}
	return tools
}

// The goldens record the tools the old system offers, in its order: the
// runner group's (its cloud transfer tools last, the server having an
// object store), the s3 group's, the web group's, activate_skill, the
// background tools, AskUserQuestion last; with no group selected, the background tools and
// AskUserQuestion still. activate_skill offers the selected skills only,
// by name.
func TestGoldensKeepTheirTools(t *testing.T) {
	order := func(scenario, lane string) string {
		var out []string
		for _, tool := range upstreamTools(t, readGolden(t, scenario).Transcript, lane, 0) {
			out = append(out, tool.(map[string]any)["name"].(string))
		}
		return strings.Join(out, ", ")
	}
	tests := []struct{ scenario, lane, want string }{
		{"s7-queue-while-busy", "main", "exec_command, use_environment, query_environments, Read, Edit, Write, Glob, Grep, TodoWrite, " +
			"cloud_pull, cloud_push, cloud_tree, TaskStop, write_stdin, AskUserQuestion"},
		{"s8-ask-answer", "main", "TaskStop, write_stdin, AskUserQuestion"},
		{"s4-plain-send", "main", "TaskStop, write_stdin, AskUserQuestion"},
		// D-tord-2: web alone brings Read and Grep after its own tools;
		// with runner they stay in its place.
		{"s17-web-skills", "web", "WebSearch, WebFetch, Read, Grep, activate_skill, TaskStop, write_stdin, AskUserQuestion"},
		{"s17-web-skills", "full", "exec_command, use_environment, query_environments, Read, Edit, Write, Glob, Grep, TodoWrite, " +
			"cloud_pull, cloud_push, cloud_tree, WebSearch, WebFetch, activate_skill, TaskStop, write_stdin, AskUserQuestion"},
		{"s17-web-skills", "objects", "get_download_url, get_object_info, TaskStop, write_stdin, AskUserQuestion"},
	}
	for _, tt := range tests {
		if got := order(tt.scenario, tt.lane); got != tt.want {
			t.Errorf("%s %s: %s, want %s", tt.scenario, tt.lane, got, tt.want)
		}
	}
	for _, tool := range upstreamTools(t, readGolden(t, "s17-web-skills").Transcript, "web", 0) {
		m := tool.(map[string]any)
		if m["name"] != "activate_skill" {
			continue
		}
		enum := m["parameters"].(map[string]any)["properties"].(map[string]any)["name"].(map[string]any)["enum"]
		if got, _ := json.Marshal(enum); string(got) != `["alpha-review","zeta-notes"]` {
			t.Errorf("s17 activate_skill offers %s", got)
		}
	}
}

// The rules the phase 3 goldens claim, read from the goldens.
func TestPhase3GoldensKeepTheirRules(t *testing.T) {
	s10 := readGolden(t, "s10-session-list").Transcript
	first := firstTree(httpFrame(t, s10, "after first run")["body"])["branches"].([]any)[0].(map[string]any)
	if first["has_unread"] != true || first["title"] != "Summarize the q..." {
		t.Errorf("s10 after the first run: %v", first)
	}
	frames := s10["streams"].(map[string]any)["activity"].([]any)
	delta := frames[1].(map[string]any)["event"].(map[string]any)
	if _, ok := delta["snapshot"]; ok || len(delta["activities"].(map[string]any)) != 1 {
		t.Errorf("s10 delta frame: %v", delta)
	}
	s11 := readGolden(t, "s11-delete-branch").Transcript
	kept := s11["streams"].(map[string]any)["kept"].([]any)
	if last := kept[len(kept)-1].(map[string]any)["event"].(map[string]any); last["type"] != "RUN_FINISHED" {
		t.Errorf("s11 kept ends with %v", last["type"])
	}
	s12 := readGolden(t, "s12-regenerate").Transcript
	regen := s12["upstream"].(map[string]any)["regen"].([]any)[1].(map[string]any)["messages"].([]any)
	if users := countRole(regen, "user"); users != 1 {
		t.Errorf("s12 regenerate sent %d user messages", users)
	}
	s13 := readGolden(t, "s13-root-edit-switch").Transcript
	for _, step := range []string{"a", "b"} {
		root := httpFrame(t, s13, step)["body"].(map[string]any)["messages"].([]any)[0].(map[string]any)
		if total := root["branch"].(map[string]any)["total"]; total != json.Number("2") {
			t.Errorf("s13 %s root total %v", step, total)
		}
	}
	s15 := readGolden(t, "s15-image-message").Transcript
	img := s15["upstream"].(map[string]any)["img"].([]any)[0].(map[string]any)["messages"].([]any)[0].(map[string]any)
	if urls, _ := img["images"].([]any); len(urls) != 1 || !strings.HasPrefix(urls[0].(string), "data:image/png;base64,") {
		t.Errorf("s15 upstream image %v", img["images"])
	}
}

func countRole(msgs []any, role string) int {
	n := 0
	for _, m := range msgs {
		if m.(map[string]any)["role"] == role {
			n++
		}
	}
	return n
}
