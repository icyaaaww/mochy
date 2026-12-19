package tool

import (
	"context"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
)

func TestSetSessionTitleToolMeta(t *testing.T) {
	tl := New(nil)
	tr := tl.Traits()
	if tr.Idempotent != tool.Yes || tr.Yieldable != tool.No || tr.ConcurrentSafe != tool.Yes ||
		!tr.NoSpill || !tr.EveryRun || !tr.MainSessionOnly || tr.Group != "interaction" {
		t.Fatalf("unexpected traits: %+v", tr)
	}
	info, err := tl.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != Name {
		t.Fatalf("name = %q, want %q", info.Name, Name)
	}
	if !strings.Contains(info.Desc, "rename") || info.ParamsOneOf == nil {
		t.Fatalf("unexpected info: %+v", info)
	}
	if _, err := tl.InvokableRun(context.Background(), `{"title":"x"}`); err == nil {
		t.Fatal("expected error without scope")
	}
}
