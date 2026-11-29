package stream

import (
	"strings"
	"testing"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
)

// transferLog is a transfer call's own stream: the progress it reported,
// throttled where it was reported.
func transferLog(t *testing.T) *log {
	l := newLog(t).genStart(1, 0)
	for _, p := range []tool.Progress{{Total: 2, TotalBytes: 8}, {Done: 1, Total: 2, Bytes: 3, TotalBytes: 8},
		{Done: 2, Total: 2, Bytes: 8, TotalBytes: 8}} {
		ev, err := runevent.NewCustom(toolProgressName, p)
		if err != nil {
			t.Fatal(err)
		}
		l = l.ev(ev)
	}
	return l
}

func isTransfer(done int) func(frame) bool {
	return func(f frame) bool {
		v, _ := f.ev["value"].(map[string]any)
		return f.is(toolProgressName) && v["done"] == float64(done)
	}
}

// A foreground cloud_pull's progress reaches its card as the old transfer
// tool_progress: after the call's start, one per report, with no id and
// the old keys in their order (no round); once the result is shown its
// stream is no longer followed and nothing more is written.
func TestTransferProgress(t *testing.T) {
	pl, cl := parentLog(t, "cloud_pull"), transferLog(t)
	parent, child := newFeed(pl), newFeed(cl)
	d := &delegations{sets: make(chan []execapp.Delegation, 4)}
	parent.release(seqOf(t, pl, string(runevent.ToolCallEnd), 1))
	child.release(seqOf(t, cl, toolProgressName, 2))
	d.sets <- []execapp.Delegation{{Exec: "pull", Call: "call_agent"}}
	ch := liveServe(t, Fresh(), parent, subagents(child, d))

	// The follow starts once the call's start is written, so the reports
	// may come before or after the rest of the call's frames.
	fs := until(t, ch, "the first report", isTransfer(1))
	var reports []rawFrame
	for _, r := range fs {
		if r.frame(t).is(toolProgressName) {
			reports = append(reports, r)
		}
	}
	if len(reports) != 2 {
		t.Fatalf("reports %v, want 2", reports)
	}
	first, last := reports[0], reports[1]
	if want := `"type":"CUSTOM","name":"tool_progress","value":{"tool_call_id":"call_agent","done":0,"total":2,"bytes":0,"total_bytes":8}}`; !strings.HasSuffix(first.data, want) || first.id != "" {
		t.Fatalf("frame id %q data %s\nwant no id and %s", first.id, first.data, want)
	}
	if !strings.Contains(last.data, `"bytes":3`) || !strings.Contains(fs[1].data, `"type":"TOOL_CALL_START","toolCallId":"call_agent"`) {
		t.Fatalf("frames %v", fs)
	}
	child.release(int64(len(cl.cs)))
	until(t, ch, "the last report", isTransfer(2))

	parent.release(seqOf(t, pl, string(runevent.ToolCallResult), 1))
	until(t, ch, "the result", func(f frame) bool { return f.typ() == "TOOL_CALL_RESULT" })
	waitEnded(t, child, "the transfer after the result")
	parent.release(int64(len(pl.cs)))
	for _, r := range until(t, ch, "the end", func(f frame) bool { return f.typ() == "RUN_FINISHED" }) {
		if r.frame(t).is(toolProgressName) {
			t.Fatal("progress after the result")
		}
	}
}
