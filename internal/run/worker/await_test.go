package worker_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/worker"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var awaitPayload = toolsapp.AwaitPayload{Scope: toolrt.AwaitScope{Exec: "x9"}, Deferred: tool.Deferred{Exec: "x9"}}

// awaitFunc is an Awaits whose Run is one function.
type awaitFunc func(context.Context, toolsapp.AwaitPayload, kernel.LeaseRef, <-chan struct{}) error

func (f awaitFunc) Run(ctx context.Context, p toolsapp.AwaitPayload, l kernel.LeaseRef, y <-chan struct{}) error {
	return f(ctx, p, l, y)
}
func (awaitFunc) GivenUpIn(context.Context, store.Tx, workdomain.ItemID) error { return nil }

// The Terminal hook gives up the item's call by the item's id.
func TestAwaitGivenUpTerminal(t *testing.T) {
	u := &kindUses{}
	it, err := workdomain.RestoreItem(workdomain.ItemSnapshot{ID: "i9", Kind: toolsapp.KindAwait, FenceKey: "exec:x9",
		State: workdomain.Dead, Spec: workdomain.KindSpec{MaxAttempts: 1, Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Second}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.AwaitGivenUpTerminal(u, nil)(t.Context(), nil, *it, workdomain.ItemTerminated{}, kernel.LeaseRef{}); err != nil {
		t.Fatal(err)
	}
	if len(u.got) != 1 || u.got[0] != "given up i9" {
		t.Fatalf("calls %q, want the item given up", u.got)
	}
}

// TestAwaitPersistedForm pins the v1 encoding: items already in the queue
// must keep decoding after a release.
func TestAwaitPersistedForm(t *testing.T) {
	stored := `{"v":1,"owner":"o1","run":"r1","run_exec":"x0","exec":"x1",` +
		`"deferred":{"kind":"background","exec":"x1","pos":{"Path":"n1","Round":2,"Index":1},"handle":"aA=="}}`
	if got := toolsapp.AwaitFenceKey([]byte(stored)); got != "exec:x1" {
		t.Fatalf("AwaitFenceKey = %q, want exec:x1", got)
	}
	var got toolsapp.AwaitPayload
	h := worker.AwaitHandler(awaitFunc(func(_ context.Context, p toolsapp.AwaitPayload, _ kernel.LeaseRef, _ <-chan struct{}) error {
		got = p
		return nil
	}))
	if err := h(context.Background(), []byte(stored), kernel.LeaseRef{}, nil); err != nil {
		t.Fatalf("handler: %v", err)
	}
	var want toolsapp.AwaitPayload
	want.Scope.Owner, want.Scope.Run, want.Scope.RunExec, want.Scope.Exec = "o1", "r1", "x0", "x1"
	want.Deferred.Kind, want.Deferred.Exec, want.Deferred.Handle = "background", "x1", []byte("h")
	want.Deferred.Pos = kernel.Pos{Path: "n1", Round: 2, Index: 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded %+v, want %+v", got, want)
	}
}

func TestAwaitHandler(t *testing.T) {
	errRun := errors.New("await failed")
	p := awaitPayload
	p.Scope.Owner, p.Scope.Run = "o1", "r1"
	good, err := toolsapp.EncodeAwait(p)
	if err != nil {
		t.Fatal(err)
	}
	lease := kernel.LeaseRef{Key: kernel.ExecFenceKey(p.Scope.Exec), Gen: 4}
	tests := []struct {
		name    string
		payload []byte
		runErr  error
		wantErr error
		wantRun bool
	}{
		{"runs the decoded call under the lease", good, nil, nil, true},
		{"returns the run error", good, errRun, errRun, true},
		{"keeps world offline for the kind to reschedule", good, toolsdomain.ErrWorldOffline, toolsdomain.ErrWorldOffline, true},
		{"bad payload is final and does not run", []byte("{"), nil, toolsapp.ErrBadPayload, false},
		{"unknown version does not run", []byte(`{"v":9,"exec":"x1","deferred":{}}`), nil, toolsapp.ErrBadPayload, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ran bool
			yield := make(chan struct{})
			h := worker.AwaitHandler(awaitFunc(func(_ context.Context, got toolsapp.AwaitPayload, l kernel.LeaseRef, y <-chan struct{}) error {
				ran = true
				if y != yield {
					t.Error("the attempt's yield signal was not passed on")
				}
				if !reflect.DeepEqual(got, p) {
					t.Errorf("payload = %+v, want %+v", got, p)
				}
				if l != lease {
					t.Errorf("lease = %+v, want %+v", l, lease)
				}
				return tt.runErr
			}))
			err := h(context.Background(), tt.payload, lease, yield)
			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if ran != tt.wantRun {
				t.Fatalf("ran = %v, want %v", ran, tt.wantRun)
			}
		})
	}
}

// The production job is run's Awaits.
var _ worker.Awaits = (*app.Awaits)(nil)
