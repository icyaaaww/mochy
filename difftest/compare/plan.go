package compare

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/mochyai/difftest/scenario"
)

// CheckPlan holds a record to the Plan of its scenario, whichever system
// made it; a scenario with no Plan has nothing to check. Each broken rule
// is one Diff with Old "<invariant>":
//   - requests: every lane got as many model calls as it has scripted
//     replies, and no lane the script does not name got any;
//   - tokens: a branch's token is in its lane, its stream and its history,
//     and in no other lane, stream or HTTP frame (nothing of one branch
//     reached another);
//   - results: in every model call, each tool call of the history has one
//     tool message and each tool message answers a call there; on every
//     stream each tool call started once and has one result.
func CheckPlan(s scenario.Scenario, tr scenario.Transcript) []Diff {
	if s.Plan == nil {
		return nil
	}
	var out []Diff
	out = append(out, planRequests(s, tr)...)
	out = append(out, planTokens(s.Plan, tr)...)
	out = append(out, planResults(tr)...)
	return out
}

func broken(ch string, i int, rule, got string) Diff {
	return Diff{Channel: ch, Index: i, Path: "plan invariant: " + rule, Old: "<invariant>", New: got}
}

func planRequests(s scenario.Scenario, tr scenario.Transcript) []Diff {
	var out []Diff
	for _, lane := range sortedKeys(s.Upstream) {
		if want, got := len(s.Upstream[lane]), len(tr.Upstream[lane]); want != got {
			out = append(out, broken("upstream/"+lane, got, "model calls are the planned ones", fmt.Sprintf("%d, planned %d", got, want)))
		}
	}
	for _, lane := range sortedKeys(tr.Upstream) {
		if _, planned := s.Upstream[lane]; !planned {
			out = append(out, broken("upstream/"+lane, 0, "model calls are the planned ones", fmt.Sprintf("%d in a lane the script does not name", len(tr.Upstream[lane]))))
		}
	}
	return out
}

// planTokens finds each branch's token in the text of every channel.
func planTokens(p *scenario.Plan, tr scenario.Transcript) []Diff {
	text := map[string]string{}
	for lane, reqs := range tr.Upstream {
		text["upstream/"+lane] = jsonText(reqs)
	}
	for name, frames := range tr.Streams {
		text["streams/"+name] = jsonText(frames)
	}
	for _, h := range tr.HTTP {
		text["http/"+h.Step] += jsonText(h.Body)
	}
	var out []Diff
	for _, b := range p.Branches {
		own := map[string]bool{"upstream/" + b.Lane: true, "streams/" + b.Stream: true, "http/" + b.History: true}
		for _, ch := range sortedKeys(text) {
			has := strings.Contains(text[ch], b.Token)
			switch {
			case has && !own[ch]:
				out = append(out, broken(ch, 0, "a branch's token is only in what the branch made", "token "+b.Token+" of another branch"))
			case !has && own[ch]:
				out = append(out, broken(ch, 0, "a branch's token is in what the branch made", "token "+b.Token+" missing"))
			}
		}
	}
	return out
}

func planResults(tr scenario.Transcript) []Diff {
	var out []Diff
	for _, lane := range sortedKeys(tr.Upstream) {
		for i, req := range tr.Upstream[lane] {
			calls, results := map[string]int{}, map[string]int{}
			for _, m := range req.Messages {
				for _, c := range m.ToolCalls {
					calls[c.ID]++
				}
				if m.Role == "tool" {
					results[m.ToolCallID]++
				}
			}
			for _, id := range sortedKeys(calls) {
				if calls[id] != 1 || results[id] != 1 {
					out = append(out, broken("upstream/"+lane, i, "every tool call has one result",
						fmt.Sprintf("call %s: %d times, %d results", id, calls[id], results[id])))
				}
			}
			for _, id := range sortedKeys(results) {
				if calls[id] == 0 {
					out = append(out, broken("upstream/"+lane, i, "every tool result answers a call", "result of "+id+" with no call"))
				}
			}
		}
	}
	for _, name := range sortedKeys(tr.Streams) {
		starts, results := map[string]int{}, map[string]int{}
		for _, f := range tr.Streams[name] {
			ev, _ := f.Event.(map[string]any)
			id, _ := ev["toolCallId"].(string)
			switch ev["type"] {
			case "TOOL_CALL_START":
				starts[id]++
			case "TOOL_CALL_RESULT":
				results[id]++
			}
		}
		for _, id := range sortedKeys(starts) {
			if starts[id] != 1 || results[id] != 1 {
				out = append(out, broken("streams/"+name, 0, "every tool call has one result",
					fmt.Sprintf("call %s: started %d times, %d results", id, starts[id], results[id])))
			}
		}
		for _, id := range sortedKeys(results) {
			if starts[id] == 0 {
				out = append(out, broken("streams/"+name, 0, "every tool result answers a call", "result of "+id+" with no start"))
			}
		}
	}
	return out
}

func jsonText(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
