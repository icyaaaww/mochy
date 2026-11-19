//go:build darwin || linux

package toolrttest

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

var intentCases = []testCase{
	{"IntentDefers", testIntentDefers},
	{"IntentNotAwaitable", testIntentNotAwaitable},
}

// An Intent call only encodes: it yields its Deferred, never runs the eino
// tool, reports no progress, and gives the same Deferred when repeated.
func testIntentDefers(t *testing.T, c *env) {
	for _, tc := range []struct {
		name string
		kind tool.DeferKind
	}{
		{Ask, tool.DeferQuestion},
		{Delegate, tool.DeferDelegation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv, rec := c.inv(tc.name, 1, args{Text: "intent"})
			first := wantDeferred(t, c, inv, tc.kind)
			again := wantDeferred(t, c, inv, tc.kind)
			if !reflect.DeepEqual(first, again) {
				t.Fatalf("repeated Intent gave %+v, then %+v", first, again)
			}
			if len(first.Intent) == 0 {
				t.Fatal("Deferred carries no intent")
			}
			if n := c.f.st.runsOf(tc.name); n != 0 {
				t.Fatalf("Intent tool ran directly %d times", n)
			}
			if got := rec.seen(); len(got) != 0 {
				t.Fatalf("Intent reported progress %v", got)
			}
		})
	}
}

func wantDeferred(t *testing.T, c *env, inv toolrt.Invocation, kind tool.DeferKind) tool.Deferred {
	t.Helper()
	o, err := c.s.Exec(testCtx(t), inv)
	must(t, "Exec "+inv.Name, err)
	if o.Deferred == nil {
		t.Fatalf("Exec %s gave result %q, want a Deferred", inv.Name, text(o))
	}
	d := *o.Deferred
	if d.Kind != kind || d.Exec != inv.Exec || d.Pos != inv.Pos {
		t.Fatalf("Deferred = {%s %q %+v}, want {%s %q %+v}", d.Kind, d.Exec, d.Pos, kind, inv.Exec, inv.Pos)
	}
	return d
}

func testIntentNotAwaitable(t *testing.T, c *env) {
	for _, name := range []string{Ask, Delegate} {
		inv, rec := c.inv(name, 1, args{Text: "intent"})
		o, err := c.s.Exec(testCtx(t), inv)
		must(t, "Exec "+name, err)
		if o.Deferred == nil {
			t.Fatalf("Exec %s did not defer", name)
		}
		_, err = c.s.Await(testCtx(t), awaitScope(inv.Scope), *o.Deferred, rec)
		if !errors.Is(err, toolrt.ErrNotAwaitable) {
			t.Fatalf("Await(%s) err = %v, want ErrNotAwaitable", o.Deferred.Kind, err)
		}
	}
}
