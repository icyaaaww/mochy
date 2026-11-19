package data_test

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
)

// nulJSON is a JSON payload whose string decodes to NUL, as a tool or model
// output marshals it.
const nulJSON = `{"out":"a\u0000b"}`

func wantReplaced(t *testing.T, what string, b []byte) {
	t.Helper()
	var v struct{ Out string }
	if err := json.Unmarshal(b, &v); err != nil || v.Out != "a�b" {
		t.Fatalf("%s = %q (%v), want a U+FFFD b", what, b, err)
	}
}

// testNUL: a chunk and an inline result holding NUL commit,
// read back with U+FFFD, and a repeated write does not fail.
func testNUL(t *testing.T, e *env) {
	id, l := newStream(t, e)
	must(t, "chunk", appendChunks(t, e, id, 0, l, data(1, l.Gen, 1, nulJSON)))
	must(t, "chunk again", appendChunks(t, e, id, 1, l, data(2, l.Gen, 1, nulJSON)))
	var cs []domain.Chunk
	must(t, "read chunks", do(t, e, func(u app.Unit) error {
		var err error
		cs, err = u.Stream().ReadRange(bg, id, 1, 2)
		return err
	}))
	if len(cs) != 2 {
		t.Fatalf("chunks %+v", cs)
	}
	for _, c := range cs {
		wantReplaced(t, "chunk payload", c.Payload)
	}

	root, lease := startRoot(t, e, domain.KindTool, "")
	a, err := e.svc.OpenAttempt(bg, root, *lease, 0, false, nil)
	must(t, "open", err)
	must(t, "end", e.svc.End(bg, a, domain.Outcome{Status: domain.Failed, FailureKind: "internal", Reason: "a\x00b"},
		domain.ResultRef{Inline: []byte(nulJSON)}))
	st, err := e.svc.ReadResult(bg, root)
	must(t, "read result", err)
	wantReplaced(t, "inline result", st.Result.Inline)
	if x, _ := get(t, e, root); x.Outcome().Reason != "a�b" {
		t.Fatalf("outcome reason %q", x.Outcome().Reason)
	}
}
