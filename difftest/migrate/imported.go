package migrate

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mochyai/difftest/compare"
	"github.com/mochyai/difftest/scenario"
)

// Imported are the decided differences between the old system reading
// its own database and the new server reading the import of it (D-mp50 rows in
// mochy/docs/architecture/06-decisions.md).
var Imported = []compare.Intended{
	// An inline image the old history held as base64 is a blob after the
	// import; the history still shows its bytes, and the key of its blob.
	{ID: "imported-image-key", Decision: "D-mp50-5", Channel: "http",
		Path: "body.messages.*.user_input_multi_content.*.image.extra", Old: "<missing>", New: `{"s3_key":...}`,
		Same: func(o, n string) bool { return o == `<missing>` && strings.HasPrefix(n, `{"s3_key":"`) }},
	// An uploaded image over the old inline limit (10MB) the old history
	// showed without bytes; the new server links its blob.
	{ID: "image-over-inline-limit", Decision: "D-reh-14", Channel: "http",
		Path: "body.messages.*.user_input_multi_content.*.image.url", Old: "<missing>", New: `"/api/blob/..."`,
		Same: func(o, n string) bool { return o == `<missing>` && strings.HasPrefix(n, `"/api/blob/`) }},
	// A reply the old history gave an empty response_meta; the new server gives none.
	{ID: "empty-response-meta", Decision: "D-reh-14", Channel: "http",
		Path: "body.messages.*.response_meta", Old: "{}", New: "<missing>"},
	// The same for an image the model generated, held inline before.
	{ID: "imported-output-image-key", Decision: "D-mp50-5", Channel: "http",
		Path: "body.messages.*.assistant_output_multi_content.*.image.extra", Old: "<missing>", New: `{"s3_key":...}`,
		Same: func(o, n string) bool { return o == `<missing>` && strings.HasPrefix(n, `{"s3_key":"`) }},
	// eino's provider extras the old history stored and no client reads:
	// the reasoning text, which the message's reasoning_content holds.
	{ID: "imported-reasoning-extra", Decision: "D-mp50-5", Channel: "http",
		Path: "body.messages.*.extra.reasoning-content", Old: "<text>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && strings.HasPrefix(o, `"`) }},
	// An old row whose completion left out the reasoning its total counts
	// (Gemini before 10-13, Grok) is imported with that reasoning in its
	// output, as the new server records its own calls: the summary's completion grows
	// by it. Only growth passes; the cell's prompt, total and cost are
	// still compared as they are, so the growth is the reasoning the old
	// total held, no more.
	{ID: "imported-reasoning-in-output", Decision: "D-utk-2", Channel: "http",
		Path: "body.*.completion_tokens", Old: "<n>", New: "<n + reasoning>", Same: grows},
	// Provider extras no codec is registered for, which no client or
	// upstream request reads: the DeepSeek client's stream-tail piece of
	// thinking (beside the whole reasoning_content) and an old openai
	// client's response id.
	{ID: "imported-deepseek-reasoning-extra", Decision: "D-reh-6", Channel: "http",
		Path: "body.messages.*.extra._eino_deepseek_reasoning_content", Old: "<text>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && strings.HasPrefix(o, `"`) }},
	{ID: "imported-claude-thinking-extra", Decision: "D-reh-6", Channel: "http",
		Path: "body.messages.*.extra._eino_claude_thinking", Old: "<text>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && strings.HasPrefix(o, `"`) }},
	{ID: "imported-claude-cache-extra", Decision: "D-reh-6", Channel: "http",
		Path: "body.messages.*.extra._eino_claude_cache_creation_input_tokens", Old: "<number>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && o != `<missing>` && !strings.HasPrefix(o, `"`) }},
	{ID: "imported-response-id-extra", Decision: "D-reh-6", Channel: "http",
		Path: "body.messages.*.extra.openai-response-id", Old: "<text>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && strings.HasPrefix(o, `"`) }},
	// A call's type a stream chunk left empty; the new server names every call a
	// function, which is all a call is, and no client reads it.
	{ID: "imported-tool-call-type", Decision: "D-reh-6", Channel: "http",
		Path: "body.messages.*.tool_calls.*.type", Old: `""`, New: `"function"`},
	// An old call kept its provider extras on itself; the new server keeps a reply's
	// Gemini call signatures on the reply by call id and no call extra
	// (the openai Responses item id and status are read by nothing).
	{ID: "imported-call-extra", Decision: "D-reh-7", Channel: "http",
		Path: "body.messages.*.tool_calls.*.extra", Old: "<object>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && strings.HasPrefix(o, `{`) }},
	// The same for an output part's extras (a Responses item id; a Gemini
	// part's signature, which moves onto the reply): the new server keeps none on
	// parts, its own replies' too.
	{ID: "imported-part-extra", Decision: "D-reh-7", Channel: "http",
		Path: "body.messages.*.assistant_output_multi_content.*.extra", Old: "<object>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && strings.HasPrefix(o, `{`) }},
	{ID: "imported-call-signatures", Decision: "D-reh-7", Channel: "http",
		Path: "body.messages.*.extra.gemini_call_signatures", Old: "<missing>", New: "<object>",
		Same: func(o, n string) bool { return o == `<missing>` && strings.HasPrefix(n, `{`) }},
	// A Gemini output part's own signature goes on the reply, in part
	// order, where the new server keeps it (D-ext-1).
	{ID: "imported-part-signatures", Decision: "D-ext-1", Channel: "http",
		Path: "body.messages.*.extra.gemini_part_signatures", Old: "<missing>", New: "<array>",
		Same: func(o, n string) bool { return o == `<missing>` && strings.HasPrefix(n, `[`) }},
	// Pairings are not imported, so a machine channel is imported with no
	// computer, listed in machine mode without a machine_id until the owner
	// chooses the computer paired again (D-imp-2).
	{ID: "imported-machine-unbound", Decision: "D-imp-2", Channel: "http",
		Path: "body.*.machine_id", Old: "<id>", New: "<missing>",
		Same: func(o, n string) bool { return n == `<missing>` && strings.HasPrefix(o, `"`) }},
	// The new server keeps no request latency, so its summary's average is 0 for every
	// record, imported or not: a known gap, not the import's.
	{ID: "usage-latency-gap", Decision: "v1-gaps/model.md code:model#42", Channel: "http",
		Path: "body.*.avg_latency_ms", Old: "<number>", New: "0",
		Same: func(o, n string) bool { return n == "0" && o != `<missing>` && !strings.HasPrefix(o, `"`) }},
}

// dropAborted removes from the new server's history responses the results the import
// gave calls the old history left without one (negative ids, the text the
// old system sent the model for them), and points the next message at
// the call, as the old history did. It returns how many it removed.
func dropAborted(tr scenario.Transcript) int {
	n := 0
	for i, f := range tr.HTTP {
		ms, ok := at(f.Body, "messages").([]any)
		if !ok {
			continue
		}
		parent := map[float64]any{}
		kept := ms[:0:0]
		for _, m := range ms {
			mm, _ := m.(map[string]any)
			id, _ := mm["id"].(float64)
			if mm["role"] == "tool" && id < 0 && mm["content"] == "Aborted. The tool may have partially executed." {
				parent[id] = mm["parent_id"]
				n++
				continue
			}
			kept = append(kept, m)
		}
		for _, m := range kept {
			mm, _ := m.(map[string]any)
			if p, ok := mm["parent_id"].(float64); ok {
				if to, gone := parent[p]; gone {
					mm["parent_id"] = to
				}
			}
		}
		body, _ := f.Body.(map[string]any)
		body["messages"] = kept
		tr.HTTP[i].Body = body
	}
	return n
}

// aside sets aside, on both sides, what the comparison does not judge, and
// returns one line per kind it set aside.
func aside(old, new scenario.Transcript) []string {
	var out []string
	if n := dropAborted(new); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-mp50-6): %d history rows are the result a call left without one gets", n))
	}
	if n := dropOldKeys(old, new, inboxTags); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-mp50-2, v1-gaps/inbox.md commits-3#27): %d delivered messages keep no inbox tag or _continues_run", n))
	}
	if n := dropOldKeys(old, new, fileKeys); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-reh-13): %d messages keep no old read witness or file notice", n))
	}
	if n := opaqueImageKeys(old, new); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-mp50-5): %d image parts name their own store's key on each side (the new server keys by content and mime)", n))
	}
	emptyExtras(old, new)
	if n := foldTrailingText(old, new); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-reh-3): %d replies hold their content as a text part after their reasoning parts", n))
	}
	if n := foldOneTextPart(old, new); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-reh-3): %d replies whose one text part is their content hold the content alone", n))
	}
	if n := foldLeadingThought(old, new); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-reh-12): %d replies hold their reasoning_content as a reasoning part before their text parts too", n))
	}
	if n := foldMissingImages(old, new); n > 0 {
		out = append(out, fmt.Sprintf("imported (D-mp50-5): %d images the old store no longer holds are the note %q", n, missingImage))
	}
	if n := repointHidden(old); n > 0 {
		out = append(out, fmt.Sprintf("decided (D-hist-2): %d old history parents were hidden messages, the new server names the nearest visible one", n))
	}
	if n := dropToolGroups(old) + dropToolGroups(new); n > 0 {
		out = append(out, "deployment (v1-gaps/agent.md docs-1#40): default_config.tools are the groups the server registers, not imported data")
	}
	return out
}

// inboxTags are the extra keys an old delivery wrote that the new server does not
// keep: the inbox is not imported (D-mp50-2) and the new server does not mark a
// notice that continues a run (v1-gaps/inbox.md commits-3#27).
var inboxTags = []string{"_inbox_id", "_inbox_kind", "_inbox_submission_id", "_continues_run"}

// fileKeys are the old file tools' state on a message: a read witness
// naming an old environment and the change notices delivered with it.
// Environments are not imported (D-mp50-2), so neither is (D-reh-13).
var fileKeys = []string{"_file_state", "_file_notices"}

// dropOldKeys takes off the old side the extra keys of keys the new server's message
// does not have, before the transcripts are normalized: their values name
// a task (task:<id>) or an environment, and learned on one side only they
// would renumber the other's ids. It returns how many messages it changed.
func dropOldKeys(old, new scenario.Transcript, keys []string) int {
	n := 0
	for i := range min(len(old.HTTP), len(new.HTTP)) {
		om, _ := at(old.HTTP[i].Body, "messages").([]any)
		nm, _ := at(new.HTTP[i].Body, "messages").([]any)
		for j := range min(len(om), len(nm)) {
			oe, _ := at(om[j], "extra").(map[string]any)
			ne, _ := at(nm[j], "extra").(map[string]any)
			changed := false
			for _, k := range keys {
				if _, has := oe[k]; has {
					if _, kept := ne[k]; !kept {
						delete(oe, k)
						changed = true
					}
				}
			}
			if changed {
				n++
			}
		}
	}
	return n
}

// importedKey stands for an image's store key where both sides name one.
const importedKey = "<image key>"

// opaqueImageKeys makes an image part's s3_key the same placeholder on
// both sides where both name one at the same place: the import stores each
// image anew (D-mp50-5), under a key the new server derives from its bytes and mime
// type, so two old uploads of the same bytes share one key and .jpeg is
// .jpg. A part only one side keys is still judged. Done before
// normalizing, so the keys renumber nothing. It returns how many parts.
func opaqueImageKeys(old, new scenario.Transcript) int {
	n := 0
	for i := range min(len(old.HTTP), len(new.HTTP)) {
		om, _ := at(old.HTTP[i].Body, "messages").([]any)
		nm, _ := at(new.HTTP[i].Body, "messages").([]any)
		for j := range min(len(om), len(nm)) {
			op, _ := at(om[j], "user_input_multi_content").([]any)
			vp, _ := at(nm[j], "user_input_multi_content").([]any)
			for k := range min(len(op), len(vp)) {
				oe, _ := at(op[k], "image.extra").(map[string]any)
				ne, _ := at(vp[k], "image.extra").(map[string]any)
				if _, ok := oe["s3_key"].(string); !ok {
					continue
				}
				if _, ok := ne["s3_key"].(string); ok {
					oe["s3_key"], ne["s3_key"] = importedKey, importedKey
					n++
				}
			}
		}
	}
	return n
}

// emptyExtras gives a history message without extra (the side keeps none
// of the other's keys, and omits the empty map) an empty one where the
// other side's message has extra, so each key is judged by its own rule
// rather than the whole map as one leaf.
func emptyExtras(old, new scenario.Transcript) {
	for i := range min(len(old.HTTP), len(new.HTTP)) {
		om, _ := at(old.HTTP[i].Body, "messages").([]any)
		nm, _ := at(new.HTTP[i].Body, "messages").([]any)
		for j := range min(len(om), len(nm)) {
			o, _ := om[j].(map[string]any)
			n, _ := nm[j].(map[string]any)
			_, oh := o["extra"]
			_, nh := n["extra"]
			switch {
			case oh && !nh && n != nil:
				n["extra"] = map[string]any{}
			case nh && !oh && o != nil:
				o["extra"] = map[string]any{}
			}
		}
	}
}

// foldTrailingText puts back, on the new server's side, the shape of an old reply
// that kept content beside reasoning-only parts: the import made the
// content a text part after them (D-reh-3), which the client shows the
// same, and its content (host/compat oldBody). Only a new-server reply whose
// parts are the old ones and one text part equal to the old content, its
// content too, is folded. It returns how many it folded.
func foldTrailingText(old, new scenario.Transcript) int {
	n := 0
	for i := range min(len(old.HTTP), len(new.HTTP)) {
		om, _ := at(old.HTTP[i].Body, "messages").([]any)
		nm, _ := at(new.HTTP[i].Body, "messages").([]any)
		for j := range min(len(om), len(nm)) {
			o, _ := om[j].(map[string]any)
			v, _ := nm[j].(map[string]any)
			content, _ := o["content"].(string)
			op, _ := o["assistant_output_multi_content"].([]any)
			vp, _ := v["assistant_output_multi_content"].([]any)
			if content == "" || v == nil || v["content"] != content || len(vp) != len(op)+1 {
				continue
			}
			last, _ := vp[len(vp)-1].(map[string]any)
			if last["type"] != "text" || last["text"] != content {
				continue
			}
			v["assistant_output_multi_content"] = vp[:len(op)]
			n++
		}
	}
	return n
}

// foldOneTextPart gives the new server's side back the one text part an old reply
// kept beside the same content: the new server holds such a reply as its content
// alone, which the client shows the same. It returns how many it gave.
func foldOneTextPart(old, new scenario.Transcript) int {
	n := 0
	for i := range min(len(old.HTTP), len(new.HTTP)) {
		om, _ := at(old.HTTP[i].Body, "messages").([]any)
		nm, _ := at(new.HTTP[i].Body, "messages").([]any)
		for j := range min(len(om), len(nm)) {
			o, _ := om[j].(map[string]any)
			v, _ := nm[j].(map[string]any)
			op, _ := o["assistant_output_multi_content"].([]any)
			content, _ := o["content"].(string)
			if len(op) != 1 || content == "" || v == nil || v["content"] != content || v["assistant_output_multi_content"] != nil {
				continue
			}
			if p, _ := op[0].(map[string]any); p["type"] == "text" && p["text"] == content {
				v["assistant_output_multi_content"] = op
				n++
			}
		}
	}
	return n
}

// foldLeadingThought takes away, on the new server's side, the reasoning part a reply
// holds before the old one's parts: the old reply kept its thinking in
// reasoning_content alone, the new server holds it as the first part and the history
// writes it into reasoning_content too (D-reh-12). Only a part whose text
// is both sides' reasoning_content, ahead of parts the old reply has the
// same number of, is taken. It returns how many it took.
func foldLeadingThought(old, new scenario.Transcript) int {
	n := 0
	for i := range min(len(old.HTTP), len(new.HTTP)) {
		om, _ := at(old.HTTP[i].Body, "messages").([]any)
		nm, _ := at(new.HTTP[i].Body, "messages").([]any)
		for j := range min(len(om), len(nm)) {
			o, _ := om[j].(map[string]any)
			v, _ := nm[j].(map[string]any)
			thought, _ := o["reasoning_content"].(string)
			op, _ := o["assistant_output_multi_content"].([]any)
			vp, _ := v["assistant_output_multi_content"].([]any)
			if thought == "" || v == nil || v["reasoning_content"] != thought || len(op) == 0 || len(vp) != len(op)+1 {
				continue
			}
			if text, _ := at(vp[0], "reasoning.text").(string); text != thought || at(op[0], "reasoning") != nil {
				continue
			}
			v["assistant_output_multi_content"] = vp[1:]
			n++
		}
	}
	return n
}

// missingImage is the note the import puts for an image whose bytes it
// found nowhere (legacy/app missingImage, D-mp50-5).
const missingImage = "[image not kept]"

// foldMissingImages puts back, on the new server's side, the old image part where the
// import wrote the note instead: an old part naming an object by s3_key
// and the new server's part that is the note alone. The text joined from the parts
// (content, and a list's last_message) loses the notes the folded parts
// added. It returns how many parts it folded.
func foldMissingImages(old, new scenario.Transcript) int {
	n := 0
	for i := range min(len(old.HTTP), len(new.HTTP)) {
		om, _ := at(old.HTTP[i].Body, "messages").([]any)
		nm, _ := at(new.HTTP[i].Body, "messages").([]any)
		for j := range min(len(om), len(nm)) {
			o, _ := om[j].(map[string]any)
			v, _ := nm[j].(map[string]any)
			op, _ := o["user_input_multi_content"].([]any)
			vp, _ := v["user_input_multi_content"].([]any)
			folded := 0
			for k := range min(len(op), len(vp)) {
				_, key := at(op[k], "image.extra.s3_key").(string)
				if p, _ := vp[k].(map[string]any); key && p["type"] == "text" && p["text"] == missingImage {
					vp[k] = op[k]
					folded++
				}
			}
			if c, ok := v["content"].(string); ok && folded > 0 {
				v["content"] = strings.Replace(c, missingImage, "", folded)
			}
			n += folded
		}
		acts, _ := at(new.HTTP[i].Body, "activities").(map[string]any)
		oacts, _ := at(old.HTTP[i].Body, "activities").(map[string]any)
		for id, a := range acts {
			nb, _ := at(a, "branches").([]any)
			ob, _ := at(oacts[id], "branches").([]any)
			for k := range min(len(nb), len(ob)) {
				b, _ := nb[k].(map[string]any)
				last, _ := b["last_message"].(string)
				if was, _ := at(ob[k], "last_message").(string); strings.Contains(last, missingImage) &&
					strings.ReplaceAll(last, missingImage, "") == was {
					b["last_message"] = was
				}
			}
		}
	}
	return n
}

// repointHidden makes every message of an old path response whose parent
// is not in the response (a hidden message, which history leaves out) a
// child of the message before it, the nearest one shown; the first one
// shown has none (a sub-agent's branch starts below its hidden context).
func repointHidden(tr scenario.Transcript) int {
	n := 0
	for _, f := range tr.HTTP {
		if strings.Count(f.Path, "/") != 3 || !strings.HasPrefix(f.Path, "/v1/sessions/") || strings.HasSuffix(f.Path, "/activity") {
			continue
		}
		ms, _ := at(f.Body, "messages").([]any)
		ids := map[float64]bool{}
		for _, m := range ms {
			if id, ok := at(m, "id").(float64); ok {
				ids[id] = true
			}
		}
		for i, m := range ms {
			mm, _ := m.(map[string]any)
			if p, ok := mm["parent_id"].(float64); ok && !ids[p] {
				if i == 0 {
					delete(mm, "parent_id")
				} else {
					mm["parent_id"] = at(ms[i-1], "id")
				}
				n++
			}
		}
	}
	return n
}

func dropToolGroups(tr scenario.Transcript) int {
	n := 0
	for _, f := range tr.HTTP {
		if c, ok := at(f.Body, "default_config").(map[string]any); ok && strings.HasSuffix(f.Path, "/v1/agents") {
			delete(c, "tools")
			n++
		}
	}
	return n
}

// grows reports whether both leaves are whole numbers and new is above old.
func grows(o, n string) bool {
	a, errA := strconv.ParseInt(o, 10, 64)
	b, errB := strconv.ParseInt(n, 10, 64)
	return errA == nil && errB == nil && b > a
}
