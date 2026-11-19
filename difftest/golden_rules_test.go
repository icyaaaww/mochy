package difftest

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/difftest/compare"
)

// stream returns the frames of one recorded stream.
func stream(t *testing.T, g golden, name string) []map[string]any {
	t.Helper()
	raw, _ := g.Transcript["streams"].(map[string]any)[name].([]any)
	if len(raw) == 0 {
		t.Fatalf("%s: no stream %q", g.Meta["scenario"], name)
	}
	out := make([]map[string]any, len(raw))
	for i, f := range raw {
		out[i] = f.(map[string]any)
	}
	return out
}

func event(f map[string]any) map[string]any { e, _ := f["event"].(map[string]any); return e }

func last(fs []map[string]any) map[string]any { return event(fs[len(fs)-1]) }

func httpStep(t *testing.T, g golden, step string) map[string]any {
	t.Helper()
	for _, h := range g.Transcript["http"].([]any) {
		if m := h.(map[string]any); m["step"] == step {
			return m
		}
	}
	t.Fatalf("%s: no http step %q", g.Meta["scenario"], step)
	return nil
}

func upstream(t *testing.T, g golden, lane string, n int) []any {
	t.Helper()
	reqs, _ := g.Transcript["upstream"].(map[string]any)[lane].([]any)
	if len(reqs) <= n {
		t.Fatalf("%s: lane %s has %d requests, want #%d", g.Meta["scenario"], lane, len(reqs), n)
	}
	return reqs[n].(map[string]any)["messages"].([]any)
}

func replayEnds(fs []map[string]any) []map[string]any {
	var out []map[string]any
	for _, f := range fs {
		if e := event(f); e["type"] == "CUSTOM" && e["name"] == "replay_end" {
			out = append(out, f)
		}
	}
	return out
}

// Each new golden is checked against the old rule it claims.
func TestGoldensKeepTheirRules(t *testing.T) {
	t.Run("s4 plain send", func(t *testing.T) {
		g := readGolden(t, "s4-plain-send")
		fs := stream(t, g, "chat")
		var types []string
		for _, f := range fs {
			types = append(types, event(f)["type"].(string))
		}
		if types[0] != "RUN_STARTED" || types[1] != "REASONING_START" || last(fs)["type"] != "RUN_FINISHED" ||
			strings.Count(strings.Join(types, " "), "TEXT_MESSAGE_CONTENT") != 3 {
			t.Errorf("events %v", types)
		}
		if b := httpStep(t, g, "active after"); b["status"].(json.Number) != "200" || len(b["body"].(map[string]any)["runs"].([]any)) != 0 {
			t.Errorf("active %v", b)
		}
	})
	t.Run("s5 stop", func(t *testing.T) {
		g := readGolden(t, "s5-stop")
		for _, s := range []string{"chat", "held"} {
			if e := last(stream(t, g, s)); e["type"] != "RUN_ERROR" || e["code"] != "cancelled" {
				t.Errorf("%s ends %v", s, e)
			}
		}
		for _, step := range []string{"cancel", "cancel again", "cancel by run"} {
			if h := httpStep(t, g, step); h["status"].(json.Number) != "200" || h["body"].(map[string]any)["status"] != "cancelled" {
				t.Errorf("%s: %v", step, h)
			}
		}
	})
	t.Run("s6 continue", func(t *testing.T) {
		g := readGolden(t, "s6-continue")
		if e := last(stream(t, g, "chat")); e["code"] != "output_incomplete" {
			t.Errorf("first run ends %v", e)
		}
		for _, m := range upstream(t, g, "main", 1) {
			if m := m.(map[string]any); m["role"] == "assistant" || strings.Contains(m["text"].(string), "partial") {
				t.Errorf("continue request carries %v", m)
			}
		}
		again := stream(t, g, "again")
		if len(again) != 1 || last(again)["code"] != "nothing_to_continue" {
			t.Errorf("second continue %v", again)
		}
	})
	t.Run("s7 queue while busy", func(t *testing.T) {
		g := readGolden(t, "s7-queue-while-busy")
		msgs := upstream(t, g, "main", 1)
		tool, queued := msgs[len(msgs)-2].(map[string]any), msgs[len(msgs)-1].(map[string]any)
		if tool["role"] != "tool" || queued["role"] != "user" || queued["text"] != "also check the docs" {
			t.Errorf("next request ends %v, %v", tool, queued)
		}
		item := httpStep(t, g, "inbox after")["body"].(map[string]any)["items"].([]any)[0].(map[string]any)
		if item["status"] != "delivered" || item["message_id"] == "" {
			t.Errorf("inbox item %v", item)
		}
	})
	t.Run("s8 ask and answer", func(t *testing.T) {
		g := readGolden(t, "s8-ask-answer")
		if h := httpStep(t, g, "presence"); h["status"].(json.Number) != "204" {
			t.Errorf("presence %v", h)
		}
		if h := httpStep(t, g, "answer again"); h["status"].(json.Number) != "409" || h["body"].(map[string]any)["code"] != "QUESTION_NOT_PENDING" {
			t.Errorf("second answer %v", h)
		}
		msgs := upstream(t, g, "main", 1)
		if m := msgs[len(msgs)-1].(map[string]any); m["role"] != "tool" || !strings.Contains(m["text"].(string), `"Which DB?"="Postgres"`) {
			t.Errorf("last message %v", m)
		}
	})
	t.Run("s9 resume", func(t *testing.T) {
		g := readGolden(t, "s9-resume-dropped")
		for _, s := range []string{"resume", "round"} {
			fs := stream(t, g, s)
			ends := replayEnds(fs)
			if len(ends) != 1 || ends[0]["offset"] != nil || last(fs)["type"] != "RUN_FINISHED" {
				t.Errorf("%s: replay_end %v, last %v", s, ends, last(fs))
			}
		}
		if e := event(stream(t, g, "round")[0]); e["roundAfter"] == nil || e["roundAfter"] == "" {
			t.Errorf("round resume starts %v", e)
		}
		if end := g.Transcript["steps"].([]any); !slices.ContainsFunc(end, func(s any) bool {
			m := s.(map[string]any)
			r, _ := m["result"].(map[string]any)
			return strings.HasSuffix(m["step"].(string), "end after end") && r["status"] != nil && r["status"].(json.Number) == "404"
		}) {
			t.Errorf("events after the end are not a 404: %v", end)
		}
	})
}

// branchesAt is the branches of the first tree the list of step shows.
func branchesAt(t *testing.T, g golden, step string) []map[string]any {
	t.Helper()
	tree := firstTree(httpStep(t, g, step)["body"])
	if tree == nil {
		return nil
	}
	var out []map[string]any
	for _, b := range tree["branches"].([]any) {
		out = append(out, b.(map[string]any))
	}
	return out
}

// s18 records a tree's life, and a poll that timed out or left a device
// behind would record a state the old system never reached: every poll
// matched, and the list after each step shows what the step did.
func TestS18GoldenKeepsItsRules(t *testing.T) {
	g := readGolden(t, "s18-branch-life")
	polls := 0
	for _, s := range g.Transcript["steps"].([]any) {
		m := s.(map[string]any)
		name := m["step"].(string)
		if strings.Contains(name, " follow ") && m["result"] != "joined" {
			t.Errorf("%s: %v", name, m["result"])
		}
		if r, ok := m["result"].(map[string]any); ok && strings.Contains(name, " poll ") {
			polls++
			if r["matched"] != true || r["behind"] != nil {
				t.Errorf("%s: %v", name, r)
			}
		}
	}
	if polls != 13 {
		t.Errorf("%d polls, want 13: one per step, and step 8 has two requests", polls)
	}
	if n := len(g.Transcript["upstream"].(map[string]any)["life"].([]any)); n != 4 {
		t.Errorf("%d model calls, want the 4 runs of the script", n)
	}
	bySession := func(step string) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, b := range branchesAt(t, g, step) {
			out[b["session_id"].(string)] = b
		}
		return out
	}
	if n := len(branchesAt(t, g, "fork")); n != 3 {
		t.Errorf("after the fork the tree lists %d branches, want 3 (the first branch has the fork growing from its tail)", n)
	}
	for _, b := range branchesAt(t, g, "reply") {
		if b["has_unread"] != true || len(b["unread_runs"].([]any)) != 1 {
			t.Errorf("a finished run is not unread: %v", b)
		}
	}
	pinned := 0
	for _, b := range branchesAt(t, g, "pinned") {
		if b["pinned"] == true {
			pinned++
		}
	}
	if pinned != 1 {
		t.Errorf("%d branches pinned, want 1", pinned)
	}
	var marked map[string]any
	for _, b := range branchesAt(t, g, "marked unread") {
		if b["marked_unread"] == true {
			marked = b
		}
	}
	if marked == nil {
		t.Fatal("no branch marked unread")
	}
	id := marked["session_id"].(string)
	if b := bySession("run acknowledged")[id]; b["has_unread"] != true || len(b["unread_runs"].([]any)) != 0 {
		t.Errorf("acknowledging the run must leave the mark: %v", b)
	}
	if b := bySession("opened")[id]; b["has_unread"] != false || b["marked_unread"] != nil {
		t.Errorf("reading must clear the mark: %v", b)
	}
	for step, want := range map[string]int{"middle gone": 2, "one left": 1, "tree gone": 0} {
		if n := len(branchesAt(t, g, step)); n != want {
			t.Errorf("%s: %d branches, want %d", step, n, want)
		}
	}
	if acts := httpStep(t, g, "tree gone")["body"].(map[string]any)["activities"].(map[string]any); len(acts) != 0 {
		t.Errorf("a tree with no branch left is listed: %v", acts)
	}
	if b := branchesAt(t, g, "imported"); len(b) != 1 || b[0]["title"] != "Imported launch plan" {
		t.Errorf("imported list %v", b)
	}
}

// A hand edit of a frame a rule depends on is reported by compare.
func TestEditedRuleFrameIsReported(t *testing.T) {
	tests := []struct {
		name, scenario, stream string
		edit                   func(fs []any) []any
		want                   string // the reported path
	}{
		{"s9 without its replay_end", "s9-resume-dropped", "resume", func(fs []any) []any {
			return slices.DeleteFunc(fs, func(f any) bool { return event(f.(map[string]any))["name"] == "replay_end" })
		}, "event.name"},
		{"s5 with another cancel code", "s5-stop", "chat", func(fs []any) []any {
			event(fs[len(fs)-1].(map[string]any))["code"] = "internal_error"
			return fs
		}, "event.code"},
	}
	for _, tt := range tests {
		g, edited := readGolden(t, tt.scenario), readGolden(t, tt.scenario)
		streams := edited.Transcript["streams"].(map[string]any)
		streams[tt.stream] = tt.edit(streams[tt.stream].([]any))
		diffs := compare.Transcripts(g.Transcript, edited.Transcript)
		if len(diffs) == 0 || diffs[0].Channel != "streams/"+tt.stream || !strings.HasPrefix(diffs[0].Path, tt.want[:5]) {
			t.Errorf("%s: %v", tt.name, diffs)
		}
	}
}
