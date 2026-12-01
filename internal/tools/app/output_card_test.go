//go:build darwin || linux

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	einotool "github.com/cloudwego/eino/components/tool"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// long is a tool whose result is n bytes of numbered lines.
type long struct{ n int }

func (long) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "Long", Desc: "long"}, nil
}

func (long) Traits() tool.Traits {
	return tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes, Group: app.GroupTodo}
}

func (l long) InvokableRun(context.Context, string, ...einotool.Option) (string, error) {
	var b strings.Builder
	for i := 0; b.Len() < l.n; i++ {
		b.WriteString("line ")
		b.WriteString(strings.Repeat("x", 40))
		b.WriteByte('\n')
	}
	return b.String()[:l.n], nil
}

// namedWorld is a call's world that knows its environment's id, as
// environment's CallWorld does.
type namedWorld struct {
	execenv.World
	id string
}

func (w namedWorld) EnvironmentID() string { return w.id }

// unwritableWorld cannot write a file.
type unwritableWorld struct{ namedWorld }

func (w unwritableWorld) FS() execenv.FS { return unwritableFS{w.namedWorld.FS()} }

type unwritableFS struct{ execenv.FS }

func (unwritableFS) Write(context.Context, execenv.Target, []byte, execenv.Guard) (execenv.Version, error) {
	return "", errors.New("disk full")
}

// card is the tool_output display of o, failing when there is none.
func card(t *testing.T, o toolrt.Outcome) (domain.Output, map[string]json.RawMessage) {
	t.Helper()
	var d map[string]json.RawMessage
	if err := json.Unmarshal(o.Display, &d); err != nil {
		t.Fatalf("display %s: %v", o.Display, err)
	}
	var c domain.Output
	if err := json.Unmarshal(d[domain.OutputKey], &c); err != nil || d[domain.OutputKey] == nil {
		t.Fatalf("display %s has no tool_output", o.Display)
	}
	return c, d
}

// A long result's card (old _display.tool_output) says where it was saved,
// in which environment, how much, and previews it without the model's
// lead line; a result that could not be saved says why, with no path.
func TestLongResultCard(t *testing.T) {
	const n = 40_000
	e := newEnv(t, append(generalTools(app.GeneralDeps{}), long{n}))

	inv := e.inv("Long", "{}")
	inv.World = namedWorld{e.world, "abc123def456"}
	o := e.exec(t, inv)
	c, _ := card(t, o)
	if o.Spill == nil || c.Path != o.Spill.Path || c.Path != domain.SpillPath(inv.Exec) || c.EnvironmentID != "abc123def456" ||
		c.OriginalBytes != n || c.SavedBytes != n || !c.Complete || c.Error != "" {
		t.Fatalf("saved card %+v, spill %+v", c, o.Spill)
	}
	if !strings.HasPrefix(c.Preview, "line x") || len(c.Preview) > domain.PreviewBytes+100 || strings.Contains(c.Preview, "[Partial preview") {
		t.Fatalf("preview %q", c.Preview)
	}
	if !strings.Contains(text(o), c.Preview) {
		t.Fatal("the card's preview is not the model's")
	}

	inv = e.inv("Long", "{}")
	inv.World = unwritableWorld{namedWorld{e.world, "abc123def456"}}
	c, _ = card(t, e.exec(t, inv))
	if c.Path != "" || c.Error != domain.UnsavedFailed || c.Complete || c.SavedBytes != 0 || c.OriginalBytes != n || c.EnvironmentID != "abc123def456" {
		t.Fatalf("failed write card %+v", c)
	}

	inv = e.inv("Long", "{}")
	inv.World = nil
	c, _ = card(t, e.exec(t, inv))
	if c.Path != "" || c.Error != domain.UnsavedNoWorld || c.EnvironmentID != "" || c.Preview == "" {
		t.Fatalf("no world card %+v", c)
	}

	small := long{100}
	e2 := newEnv(t, append(generalTools(app.GeneralDeps{}), small))
	if o := e2.exec(t, e2.inv("Long", "{}")); len(o.Display) != 0 {
		t.Fatalf("a short result has display %s", o.Display)
	}
}

// A long page keeps its web card next to the saved-result card.
func TestLongFetchKeepsItsWebCard(t *testing.T) {
	e := newEnv(t, allTools(fakeSearcher{}))
	o := e.exec(t, e.inv(app.ToolWebFetch, `{"url":"https://e.x/big"}`))
	c, d := card(t, o)
	if d["web_fetch"] == nil || c.SavedBytes != 3<<20 || c.Path == "" {
		t.Fatalf("display %s", o.Display)
	}
}
