package wiretest

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/host/wire"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
	"github.com/mochyai/mochy/internal/tool"
)

// A run with the old frontend's tool groups and a skill is shown the
// registered tools in the old system's order: the runner group's (the
// cloud transfer tools last, as with an object store), the s3 group's,
// the web group's (WebSearch whatever backend the deployment has),
// activate_skill, the background tools, AskUserQuestion. The
// order the groups are named in does not change it. Web without runner
// still brings Read and Grep, after its own tools; an agent whose model
// sees images gets Read in that same place for its attachment references,
// with no file tools. TaskStop, write_stdin
// and AskUserQuestion are in every run, without the shell or interaction
// group and in chat mode, which has no other tool and no skill (old
// biz/chat_usecase.go buildAgent: configureBackgroundTools and
// configureAskUser after the selected tools, whatever the mode).
// MonitorList and MonitorOutput are in every run too, and Monitor comes
// with the shell group; none has a place of its own in the order, so they
// follow the rest.
func TestRunToolOrder(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		p, up := toolOrderRig(t, db, 11, memorydomain.Config{})
		full := []string{"exec_command", "use_environment", "query_environments",
			"Read", "Edit", "Write", "Delete", "Glob", "Grep", "TodoWrite", "cloud_pull", "cloud_push", "cloud_tree", "WebSearch", "WebFetch",
			"activate_skill", "TaskStop", "write_stdin", "AskUserQuestion", "Monitor", "MonitorList", "MonitorOutput"}
		withS3 := slices.Insert(slices.Clone(full), slices.Index(full, "WebSearch"), "get_download_url", "get_object_info")
		every := []string{"TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}
		everyAgent := []string{"Read", "TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}
		pdf := []string{"pdf"}
		for i, tc := range []struct {
			sel  tool.Selection
			want []string
		}{
			{tool.Selection{Mode: "agent", Groups: []string{"runner", "web", "interaction"}, Skills: pdf}, full},
			{tool.Selection{Mode: "agent", Groups: []string{"interaction", "web", "runner"}, Skills: pdf}, full},
			{tool.Selection{Mode: "agent", Groups: []string{"runner", "web"}, Skills: pdf}, full},
			{tool.Selection{Mode: "agent", Groups: []string{"web", "s3", "runner"}, Skills: pdf}, withS3},
			{tool.Selection{Mode: "agent", Groups: []string{"s3"}},
				[]string{"get_download_url", "get_object_info", "Read", "TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}},
			{tool.Selection{Mode: "agent", Groups: []string{"web"}, Skills: pdf},
				[]string{"WebSearch", "WebFetch", "Read", "Grep", "activate_skill", "TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}},
			{tool.Selection{Mode: "agent", Groups: []string{"shell"}},
				[]string{"exec_command", "use_environment", "query_environments", "Read", "TaskStop", "write_stdin", "AskUserQuestion",
					"Monitor", "MonitorList", "MonitorOutput"}},
			{tool.Selection{Mode: "agent", Groups: []string{"fs", "todo"}},
				[]string{"Read", "Edit", "Write", "Delete", "Glob", "Grep", "TodoWrite", "cloud_pull", "cloud_push", "cloud_tree",
					"TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}},
			{tool.Selection{Mode: "agent", Groups: []string{"image"}},
				[]string{"Read", "generate_image", "TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}},
			{tool.Selection{Mode: "agent", Groups: []string{}}, everyAgent},
			{tool.Selection{Mode: "chat", Groups: []string{}}, every},
		} {
			p.send(toolSelectionChat(fmt.Sprintf("tools-%d", i), tc.sel))
			var got []string
			for _, tool := range upRequests(t, up)[i].Tools {
				got = append(got, tool.Function.Name)
			}

			if !slices.Equal(got, tc.want) {
				t.Fatalf("%+v: got %v, want %v", tc.sel, got, tc.want)
			}
		}
	})
}

// A run whose preset still names the retired memories group runs: the group
// selects nothing, and no dedicated memory tool or internal maintenance tool
// is offered.
func TestRetiredMemoriesGroupStillRuns(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		mem := memorydomain.DefaultConfig()
		mem.Enabled = true
		p, up := toolOrderRig(t, db, 1, mem)
		p.send(toolSelectionChat("memory-tools", tool.Selection{Mode: "agent", Groups: []string{"web", "memories"}, Skills: []string{"pdf"}}))
		var got []string
		for _, tool := range upRequests(t, up)[0].Tools {
			got = append(got, tool.Function.Name)
		}
		want := []string{"WebSearch", "WebFetch", "Read", "Grep", "activate_skill", "TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

// Every registered tool's parameter schema is closed at every object level,
// as the old system's reflected schemas were: a strict model rejects an
// argument the tool does not declare.
func TestToolSchemasAreClosed(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		p, up := toolOrderRig(t, db, 1, memorydomain.Config{})
		var registry struct {
			Tools []string `json:"tools"`
		}
		p.call(http.MethodGet, "/api/v1/registry/tools", nil, http.StatusOK, &registry)
		p.send(toolSelectionChat("schemas", tool.Selection{Mode: "agent", Groups: registry.Tools, Skills: []string{"pdf"}}))
		tools := upRequests(t, up)[0].Tools
		if len(tools) == 0 {
			t.Fatal("no tools registered")
		}
		for _, tl := range tools {
			if schema := tl.Function.Parameters; schema == nil || len(openObjects(schema, "$")) > 0 {
				t.Errorf("%s: open schema %v", tl.Function.Name, schema)
			}
		}
	})
}

func toolOrderRig(t *testing.T, db store.DB, n int, mem memorydomain.Config) (*compatProc, *fakeoai.Server) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "pdf"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pdf", "SKILL.md"), []byte("---\nname: pdf\ndescription: Read PDFs.\n---\nPDF instructions\n"), 0600); err != nil {
		t.Fatal(err)
	}
	up := fakeoai.New(t, fakeoai.Times(n, fakeoai.Text("done"))...)
	p := newCompatProcWith(t, db, wire.Options{Deploy: upDeploy(up), SkillsDirs: dir, Memory: mem})
	p.start()
	return p, up
}

func toolSelectionChat(key string, sel tool.Selection) map[string]any {
	skills := slices.Clone(sel.Skills)
	if skills == nil {
		skills = []string{}
	}
	body := agentChat(key, "", "show tools")
	body["forwardedProps"] = map[string]any{"mode": sel.Mode, "agent_config": map[string]any{"system_prompt": "test", "tools": sel.Groups, "skills": skills}}
	return body
}

// openObjects lists the paths of the objects in a JSON schema that do not
// set additionalProperties false.
func openObjects(v any, path string) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		if v["type"] == "object" && v["additionalProperties"] != false {
			out = append(out, path)
		}
		for k, c := range v {
			out = append(out, openObjects(c, path+"."+k)...)
		}
	case []any:
		for i, c := range v {
			out = append(out, openObjects(c, fmt.Sprintf("%s[%d]", path, i))...)
		}
	}
	return out
}
