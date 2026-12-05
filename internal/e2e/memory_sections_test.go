//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func writeMemoryFile(t *testing.T, memDir, rel, body string) {
	t.Helper()
	path := filepath.Join(memDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// requestWith is the last upstream request whose messages hold text.
func requestWith(t *testing.T, up *fakeoai.Server, text string) []byte {
	t.Helper()
	reqs := up.ChatRequests()
	for i := len(reqs) - 1; i >= 0; i-- {
		if strings.Contains(wireMessagesText(t, reqs[i].Body), text) {
			return reqs[i].Body
		}
	}
	t.Fatalf("no upstream request holds %q", text)
	return nil
}

type epochOnBranch struct {
	Reason   string
	Sections []string
}

func branchEpochs(c *client, branch string) []epochOnBranch {
	c.t.Helper()
	var hist struct {
		Entries []struct {
			Kind string `json:"kind"`
			Body struct {
				Reason string `json:"reason"`
				Env    struct {
					MemorySections []string `json:"memory_sections"`
				} `json:"env"`
			} `json:"body"`
		} `json:"entries"`
	}
	c.call(http.MethodGet, "/api/branches/"+branch+"/history", nil, http.StatusOK, &hist)
	var out []epochOnBranch
	for _, e := range hist.Entries {
		if e.Kind == wire.KindContextEpoch {
			out = append(out, epochOnBranch{e.Body.Reason, e.Body.Env.MemorySections})
		}
	}
	return out
}

// A preset's memory sections load when its conversation opens; another
// preset with other sections on the same branch opens a new epoch for
// them; a chat run of the branch, by override or by a chat preset, sends
// no memory at all.
func TestPresetMemorySectionsOverHTTP(t *testing.T) {
	if !supported() {
		t.Skip("desktop is built for darwin and linux only")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SKILLS_DIRS", "")
	t.Setenv("MOCHY_MEMORIES_DIR", "")

	const (
		globalFact = "Global pinned fact."
		workFact   = "Work pinned fact."
		homeFact   = "Home pinned fact."
	)
	up := fakeoai.New(t, fakeoai.Text("work ready"), fakeoai.Text("home ready"),
		fakeoai.Text("chat by override"), fakeoai.Text("chat by preset"))
	d := startDesktop(t, filepath.Join(t.TempDir(), "state"))
	d.call(http.MethodPut, "/api/v1/preferences", map[string]any{"memory_enabled": true}, http.StatusOK, nil)
	memDir := filepath.Join(home, ".agents", "memories")
	writeMemoryFile(t, memDir, "_global/summary.md", "- "+globalFact+"\n")
	writeMemoryFile(t, memDir, "sections/work/summary.md", "# Work\n- "+workFact+"\n")
	writeMemoryFile(t, memDir, "sections/home/summary.md", "# Home\n- "+homeFact+"\n")

	var listed struct {
		Sections []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"sections"`
	}
	d.call(http.MethodGet, "/api/memory/sections", nil, http.StatusOK, &listed)
	if len(listed.Sections) != 2 || listed.Sections[0].Name != "home" || listed.Sections[1].Name != "work" ||
		listed.Sections[1].Description != "Work" {
		t.Fatalf("GET /api/memory/sections = %+v", listed.Sections)
	}

	modelID := configureModel(d.client, up, "memory-sections")
	newPreset := func(id, mode string, sections []string) string {
		t.Helper()
		spec := map[string]any{"name": id, "instructions": "Be brief.", "model": modelID, "mode": mode,
			"tool_groups": []string{}, "skills": []string{}}
		if sections != nil {
			spec["memory_sections"] = sections
		}
		var out struct {
			ID   string `json:"id"`
			Spec struct {
				MemorySections []string `json:"memory_sections"`
			} `json:"spec"`
		}
		d.call(http.MethodPost, "/api/agents", map[string]any{"id": id, "spec": spec}, http.StatusCreated, &out)
		if sections != nil && !slices.Equal(out.Spec.MemorySections, sections) {
			t.Fatalf("preset %s memory_sections = %v, want %v", id, out.Spec.MemorySections, sections)
		}
		return out.ID
	}
	work := newPreset("work-agent", "agent", []string{"work"})
	homeAgent := newPreset("home-agent", "agent", []string{"home"})
	chat := newPreset("plain-chat", "chat", nil)
	run := func(a admission, want string) {
		t.Helper()
		es := d.follow(a, "").toEnd(t)
		if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != want {
			t.Fatalf("run = %q (%s), want %q", text(es), types(es), want)
		}
	}

	// The work agent opens the conversation with its section loaded and
	// the other one only listed.
	adm := d.newTree(work, "open with work")
	run(adm, "work ready")
	body := requestWith(t, up, "open with work")
	assertMemoryInSnapshot(t, body, workFact)
	assertMemoryInSnapshot(t, body, globalFact)
	if strings.Contains(string(body), homeFact) || !strings.Contains(string(body), "sections/home/summary.md") {
		t.Fatalf("unpinned section loaded or unlisted: %s", body)
	}
	if strings.Contains(string(body), "sections/work/summary.md") {
		t.Fatalf("loaded section still listed: %s", body)
	}

	// Another preset with another section on the same branch.
	run(d.send(adm.Branch, homeAgent, "switch to home"), "home ready")
	body = requestWith(t, up, "switch to home")
	if !strings.Contains(string(body), homeFact) {
		t.Fatalf("switched preset's section not loaded: %s", body)
	}
	eps := branchEpochs(d.client, adm.Branch)
	if len(eps) != 2 || eps[1].Reason != "memory_scope_changed" || !slices.Equal(eps[1].Sections, []string{"home"}) ||
		!slices.Equal(eps[0].Sections, []string{"work"}) {
		t.Fatalf("epochs after switching presets = %+v", eps)
	}

	// The same agent run as a chat, then a chat preset: no memory, no new
	// epoch.
	// Each turn's request is checked as soon as it ends: a later turn's
	// request holds the earlier text too.
	noMemory := func(said string) {
		t.Helper()
		body := string(requestWith(t, up, said))
		for _, fact := range []string{globalFact, workFact, homeFact, "summary.md"} {
			if strings.Contains(body, fact) {
				t.Fatalf("chat request for %q carries memory %q: %s", said, fact, body)
			}
		}
	}
	override := message(homeAgent, "chat by override please")
	override["agent"].(map[string]any)["chat"] = true
	var a admission
	d.call(http.MethodPost, "/api/branches/"+adm.Branch+"/messages", override, http.StatusAccepted, &a)
	run(a, "chat by override")
	noMemory("chat by override please")
	run(d.send(adm.Branch, chat, "chat preset please"), "chat by preset")
	noMemory("chat preset please")
	if eps := branchEpochs(d.client, adm.Branch); len(eps) != 2 {
		t.Fatalf("chat runs opened epochs: %+v", eps)
	}
}
