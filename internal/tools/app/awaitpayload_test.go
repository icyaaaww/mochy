package app_test

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// awaitPayloadAt is the tools.await payload of the call at pos in run,
// with the exec the round committer derives for it.
func awaitPayloadAt(run kernel.RunID, pos kernel.Pos) app.AwaitPayload {
	var p app.AwaitPayload
	p.Scope.Owner, p.Scope.Run = "o1", run
	p.Scope.RunExec = kernel.DeriveExecID("root", kernel.Pos{})
	p.Scope.Exec = kernel.DeriveExecID(string(run), pos)
	p.Deferred.Kind = "background"
	p.Deferred.Exec = p.Scope.Exec
	p.Deferred.Pos = pos
	p.Deferred.Handle = domain.EncodeHandle(domain.AwaitHandle{
		Tool: "exec_command", Provider: "machine", RefHandle: "m1", StartKey: "k1"})
	return p
}

func TestAwaitFenceKeyMatchesDerivedExec(t *testing.T) {
	tests := []struct {
		name string
		run  kernel.RunID
		pos  kernel.Pos
	}{
		{"first call", "r1", kernel.Pos{Path: "n1", Index: 0}},
		{"later ordinal", "r1", kernel.Pos{Path: "n1", Index: 3}},
		{"other run", "r2", kernel.Pos{Path: "n1", Index: 0}},
		{"zero position", "r3", kernel.Pos{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := app.EncodeAwait(awaitPayloadAt(tt.run, tt.pos))
			if err != nil {
				t.Fatalf("EncodeAwait: %v", err)
			}
			want := kernel.ExecFenceKey(kernel.DeriveExecID(string(tt.run), tt.pos))
			if got := app.AwaitFenceKey(b); got != want {
				t.Fatalf("AwaitFenceKey = %q, want %q", got, want)
			}
		})
	}
}

func TestAwaitFenceKeyBadPayload(t *testing.T) {
	for _, b := range []string{"", "{", `{"v":2,"exec":"x1","deferred":{}}`, `{"v":1,"deferred":{}}`} {
		if got := app.AwaitFenceKey([]byte(b)); got != "" {
			t.Errorf("AwaitFenceKey(%q) = %q, want empty", b, got)
		}
	}
}

func TestEncodeAwaitNeedsExec(t *testing.T) {
	p := awaitPayloadAt("r1", kernel.Pos{Path: "n1"})
	p.Scope.Exec = ""
	if _, err := app.EncodeAwait(p); !errors.Is(err, app.ErrBadPayload) {
		t.Fatalf("EncodeAwait without exec: err = %v, want ErrBadPayload", err)
	}
}
