package scenario

import "github.com/mochyai/difftest/fakeup"

// webSkills are the global skills S17 writes: two the runs select, named
// out of name order, and one they do not.
var webSkills = []Skill{
	{Name: "zeta-notes", Description: "Keeps meeting notes in the team's format.", Body: "Write notes as dated bullet lists."},
	{Name: "alpha-review", Description: "Reviews a diff for <risky> changes & missing tests.", Body: "List each risk with its file."},
	{Name: "unused-skill", Description: "Never selected by a run.", Body: "Unused."},
}

// skillChat is agentChat with the given skills selected as well.
func skillChat(run, text string, skills []any, groups ...any) map[string]any {
	body := agentChat(run, text, groups...)
	body["forwardedProps"].(map[string]any)["agent_config"].(map[string]any)["skills"] = skills
	return body
}

// WebSkills is S17: the tools a model call is offered with the web group
// and selected skills. Web alone brings Read and Grep after WebSearch and
// WebFetch; with the runner group they stay in its place, and runner
// carries the cloud transfer tools. The s3 group alone is the object
// tools. activate_skill lists the selected skills only. Computers are enabled, as on a deployment
// with a runner, so the old web group has its environment manager; none is
// paired, and nothing is called.
func WebSkills() Scenario {
	skills := []any{"zeta-notes", "alpha-review"}
	return Scenario{
		Name: "s17-web-skills",
		Assets: []string{"D-tord-1", "D-tord-2", "F:tools#52", "code:tools#25", "code:agent#49", "code:agent#50",
			"commits-1#13", "F:agent#10", "F:tools#13", "F:tools#15", "F:tools#51"},
		Upstream: map[string][]fakeup.Reply{
			"web":     append([]fakeup.Reply{text("web answer")}, spare(2)...),
			"full":    append([]fakeup.Reply{text("full answer")}, spare(2)...),
			"objects": append([]fakeup.Reply{text("objects answer")}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", Machines: true, Web: true, Skills: webSkills},
			OpenSSE{Stream: "web", Proc: "A", Path: "/v1/chat",
				Body: skillChat("run-s17-web", "look it up "+fakeup.Marker("web"), skills, "web")},
			WaitStreamEnd{Stream: "web", Timeout: 30 * sec},
			OpenSSE{Stream: "full", Proc: "A", Path: "/v1/chat",
				Body: skillChat("run-s17-full", "all of it "+fakeup.Marker("full"), skills, "web", "runner")},
			WaitStreamEnd{Stream: "full", Timeout: 30 * sec},
			OpenSSE{Stream: "objects", Proc: "A", Path: "/v1/chat",
				Body: agentChat("run-s17-objects", "where is it "+fakeup.Marker("objects"), "s3")},
			WaitStreamEnd{Stream: "objects", Timeout: 30 * sec},
		},
	}
}
