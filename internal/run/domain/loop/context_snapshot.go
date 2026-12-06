package loop

import (
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// ContextLayout is the structural request-layout version recorded on newly
// opened epochs: the current epoch's frozen prose and memory rendered as one
// user message at the head of the request. Layouts 1 and 2 share this head
// snapshot structure; ContextLayout stays at 2 so newly opened epochs are not
// upgraded again on rollback. Only pre-snapshot epochs (Layout < snapshotLayout)
// trigger layout_upgrade — new system rules and prose changes must be delivered
// via tail ContextDelta.AddNotes so deploys never rewrite existing sessions.
const ContextLayout = 2

// Snapshot is the opening user message of a request: the current epoch's
// frozen prose and its memory fragments in one <system-reminder>. Index is
// the epoch's index on the timeline. Node is the message before image
// projection. Own marks an older epoch node holding parts other than text:
// Node is then that node as stored, and its images go through the same
// projection pass as Body (ProjectionBody). Tail is appended after
// projection: the memory, when the frozen prose cannot take it in.
type Snapshot struct {
	Index int
	Node  wire.Node
	Own   bool
	Tail  wire.Parts
}

// Parts is the snapshot message's parts before image projection.
func (s *Snapshot) Parts() wire.Parts {
	return append(slices.Clip(s.Node.Parts), s.Tail...)
}

// ProjectionBody is what one image projection pass over p covers: the
// snapshot first when its images are its own, then Body.
func (p CompiledPlan) ProjectionBody() []Shown {
	if p.Snapshot == nil || !p.Snapshot.Own {
		return p.Body
	}
	return append([]Shown{{Kind: ShowNode, Index: p.Snapshot.Index}}, p.Body...)
}

// snapshotOf is the snapshot of the epoch e at index idx, nil when it shows
// nothing. The frozen prose is a native epoch's Text, or the text of an
// older node holding text parts only, joined. Memory goes into the frozen
// <system-reminder> when the prose has the shell the renderer writes, and
// otherwise follows it as a second <system-reminder>, so prose frozen in
// another format is never rewritten. Without withMemory the epoch's memory
// is left out.
func snapshotOf(idx int, e wire.Entry, withMemory bool) *Snapshot {
	ep, ok := wire.ContextEpochOf(e)
	if !ok {
		return nil
	}
	var mem []string
	for _, f := range ep.MemoryFragments {
		if f != "" && withMemory {
			mem = append(mem, f)
		}
	}
	memory := strings.Join(mem, "\n\n")
	s := &Snapshot{Index: idx, Node: wire.Node{Role: wire.RoleInjection}}
	frozen, onlyText := entryFrozenText(e)
	if n, ok := e.(wire.Node); ok {
		if !onlyText {
			s.Node, s.Own, s.Tail = n, true, textParts(memoryReminder(memory))
			return s
		}
		s.Node.Extras = n.Extras
	}
	text, tail := mergeMemory(frozen, memory)
	if text == "" {
		return nil
	}
	s.Node.Parts, s.Tail = textParts(text), textParts(tail)
	return s
}

// entryFrozenText returns the frozen text of a native context entry or of a
// legacy RoleInjection node holding text parts only. onlyText is false when a
// legacy node carries non-text parts (such as images).
func entryFrozenText(e wire.Entry) (text string, onlyText bool) {
	if n, ok := e.(wire.Node); ok {
		texts, pure := partTexts(n.Parts)
		if !pure {
			return "", false
		}
		return strings.Join(texts, ""), true
	}
	return wire.ContextText(e), true
}

// mergeMemory is the snapshot text of frozen prose with memory, and a
// second part when the prose is not in the renderer's shell.
func mergeMemory(frozen, memory string) (text, tail string) {
	switch {
	case memory == "":
		return frozen, ""
	case frozen == "":
		return memoryReminder(memory), ""
	}
	if body, ok := unwrapEpochShell(frozen); ok {
		return WrapSystemReminder(body + "\n\n" + memory + "\n\n" + ambientContextNote), ""
	}
	return frozen, memoryReminder(memory)
}

// memoryReminder is memory alone in the reminder shell, "" for none.
func memoryReminder(memory string) string {
	if memory == "" {
		return ""
	}
	return WrapSystemReminder(memory + "\n\n" + ambientContextNote)
}

// unwrapEpochShell is the body of prose renderEpochText wrote: it is
// already escaped, and escaping it again leaves it as it is. The renderer
// never writes an empty body or one holding a live reminder tag, so such
// text is not its shell and stays as frozen.
func unwrapEpochShell(text string) (string, bool) {
	body, ok := unwrapReminderShell(text)
	if !ok {
		return "", false
	}
	const tail = "\n\n" + ambientContextNote
	if len(body) <= len(tail) || !strings.HasSuffix(body, tail) {
		return "", false
	}
	return body[:len(body)-len(tail)], true
}

// partTexts is the texts of parts, and whether parts hold text only.
func partTexts(parts wire.Parts) ([]string, bool) {
	texts := make([]string, 0, len(parts))
	for _, p := range parts {
		t, ok := p.(wire.Text)
		if !ok {
			return nil, false
		}
		texts = append(texts, t.Text)
	}
	return texts, true
}
