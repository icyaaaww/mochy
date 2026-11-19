package compare

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/mochyai/difftest/scenario"
)

// Relational compares two normalized transcripts whose systems number SSE
// ids differently: the old one gives every event of a chunk the chunk's id,
// the new server gives each event its own chunk and id (MP-1c). A frame's id becomes
// <id>, so only whether a frame has one is compared; which frames share
// one is how each system chunks, not behaviour. RUN_STARTED's resumeOffset
// and liveOffset become the index of the frame of that stream whose id has
// the same chunk seq (<frame N>, or <none>), so they compare by what they
// point at, not by value. The id invariants are checked separately on the
// raw transcript (Offsets).
func Relational(old, new map[string]any) []Diff {
	return Transcripts(relabel(old), relabel(new))
}

// offsetFields are the RUN_STARTED fields that hold an SSE id.
var offsetFields = []string{"resumeOffset", "liveOffset"}

func relabel(t map[string]any) map[string]any {
	streams, _ := t["streams"].(map[string]any)
	if streams == nil {
		return t
	}
	out := make(map[string]any, len(t))
	for k, v := range t {
		out[k] = v
	}
	relabeled := make(map[string]any, len(streams))
	for name, v := range streams {
		frames, _ := v.([]any)
		copied := make([]any, len(frames))
		for i, f := range frames {
			copied[i] = relabelFrame(f, frames)
		}
		relabeled[name] = copied
	}
	out["streams"] = relabeled
	return out
}

func relabelFrame(f any, frames []any) any {
	m, ok := f.(map[string]any)
	if !ok {
		return f
	}
	c := make(map[string]any, len(m))
	for k, e := range m {
		c[k] = e
	}
	if off, _ := m["offset"].(string); off != "" {
		c["offset"] = "<id>"
	}
	ev, _ := m["event"].(map[string]any)
	if ev == nil || ev["type"] != "RUN_STARTED" {
		return c
	}
	e := make(map[string]any, len(ev))
	for k, x := range ev {
		e[k] = x
	}
	for _, k := range offsetFields {
		if n, ok := number(ev[k]); ok {
			e[k] = pointsAt(seq(n), frames)
		}
	}
	c["event"] = e
	return c
}

// pointsAt names the first frame whose id has chunk seq s.
func pointsAt(s int64, frames []any) string {
	for i, f := range frames {
		m, _ := f.(map[string]any)
		off, _ := m["offset"].(string)
		if n, err := strconv.ParseInt(off, 10, 64); err == nil && seq(n) == s {
			return fmt.Sprintf("<frame %d>", i)
		}
	}
	return "<none>"
}

func number(v any) (int64, bool) {
	switch v := v.(type) {
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case float64:
		return int64(v), true
	}
	return 0, false
}

// liveStride: a live id is attempt*liveStride+seq, a replayed one the bare
// seq, and one stream mixes both (old s8: 1000000002, then 3), so the
// order rules compare seq.
const liveStride = 1_000_000_000

func seq(id int64) int64 { return id % liveStride }

// lifecycle events never carry an SSE id.
var lifecycle = map[string]bool{"RUN_STARTED": true, "RUN_FINISHED": true, "RUN_ERROR": true}

// Offsets checks the SSE id contract of every stream in a raw transcript:
// lifecycle events carry no id, ids never decrease and a resumed stream's
// first id is at or after the requested offset (both by chunk seq), and replay_end appears
// once in a resumed stream (at most once in any other). Each broken rule
// is one Diff with Old "<invariant>". The old system gives every event of
// a chunk the chunk's id, so its recordings are held to this.
func Offsets(tr scenario.Transcript) []Diff { return offsets(tr, false) }

// StrictOffsets is Offsets for a system that gives every event its own
// id (the new server, MP-1c): ids strictly increase, so an id seen twice is reported
// too.
func StrictOffsets(tr scenario.Transcript) []Diff { return offsets(tr, true) }

func offsets(tr scenario.Transcript, strict bool) []Diff {
	names := make([]string, 0, len(tr.Streams))
	for name := range tr.Streams {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []Diff
	for _, name := range names {
		out = append(out, streamOffsets(name, tr.Opens[name], tr.Streams[name], strict)...)
	}
	return out
}

func streamOffsets(name, open string, frames []scenario.SSEFrame, strict bool) []Diff {
	ch := "streams/" + name
	var out []Diff
	broken := func(i int, rule, got string) {
		out = append(out, Diff{Channel: ch, Index: i, Path: "offset invariant: " + rule, Old: "<invariant>", New: got})
	}
	path, query, _ := strings.Cut(open, "?")
	resumed := strings.HasSuffix(path, "/events")
	q, _ := url.ParseQuery(query)
	requested, hasRequested := int64(0), false
	if v := q.Get("offset"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		requested, hasRequested = seq(n), err == nil
	}
	order := "ids never decrease"
	if strict {
		order = "ids strictly increase"
	}
	last, first, replayEnds := int64(-1), true, 0
	for i, f := range frames {
		m, _ := f.Event.(map[string]any)
		typ, _ := m["type"].(string)
		if n, _ := m["name"].(string); typ == "CUSTOM" && n == "replay_end" {
			replayEnds++
		}
		if f.Offset == "" {
			continue
		}
		if lifecycle[typ] {
			broken(i, "lifecycle event has no id", typ+" id "+f.Offset)
		}
		id, err := strconv.ParseInt(f.Offset, 10, 64)
		if err != nil {
			broken(i, "id is a number", f.Offset)
			continue
		}
		n := seq(id)
		if n < last || strict && n == last {
			broken(i, order, fmt.Sprintf("seq %d after %d (id %s)", n, last, f.Offset))
		}
		if first && hasRequested && n < requested {
			broken(i, "first resumed id is at or after the requested offset", fmt.Sprintf("seq %d before %d (id %s)", n, requested, f.Offset))
		}
		last, first = n, false
	}
	switch {
	case replayEnds > 1:
		broken(len(frames), "replay_end appears once", strconv.Itoa(replayEnds))
	case resumed && len(frames) > 0 && replayEnds == 0:
		broken(len(frames), "replay_end appears once", "0")
	}
	return out
}
