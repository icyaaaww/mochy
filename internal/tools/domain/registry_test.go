package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
)

var okTraits = tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes, Group: "fs"}

func TestValidName(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
	}{
		{"Shell", true},
		{"a", true},
		{"read_file2", true},
		{"", false},
		{"1abc", false},
		{"_x", false},
		{"has-dash", false},
		{"a" + string(make([]byte, 64)), false},
		{"A123456789012345678901234567890123456789012345678901234567890123", true},
		{"A1234567890123456789012345678901234567890123456789012345678901234", false},
	} {
		if got := ValidName(tc.name); got != tc.ok {
			t.Errorf("ValidName(%q) = %v, want %v", tc.name, got, tc.ok)
		}
	}
}

func TestRegister(t *testing.T) {
	yieldable := okTraits
	yieldable.Yieldable = tool.Yes
	for _, tc := range []struct {
		name   string
		tool   string
		traits tool.Traits
		shape  ToolShape
		want   error
	}{
		{"ok", "Read", okTraits, ToolShape{}, nil},
		{"bad name", "bad name", okTraits, ToolShape{}, ErrInvalidToolName},
		{"duplicate", "Dup", okTraits, ToolShape{}, ErrDuplicateTool},
		{"idempotent unset", "A", tool.Traits{Yieldable: tool.No, ConcurrentSafe: tool.Yes, Group: "g"}, ToolShape{}, ErrTraitsUndeclared},
		{"yieldable unset", "B", tool.Traits{Idempotent: tool.No, ConcurrentSafe: tool.Yes, Group: "g"}, ToolShape{}, ErrTraitsUndeclared},
		{"concurrent safe unset", "G", tool.Traits{Idempotent: tool.No, Yieldable: tool.No, Group: "g"}, ToolShape{}, ErrTraitsUndeclared},
		{"group empty", "C", tool.Traits{Idempotent: tool.No, Yieldable: tool.No, ConcurrentSafe: tool.No}, ToolShape{}, ErrTraitsUndeclared},
		{"yieldable intent", "D", yieldable, ToolShape{Intent: true}, ErrToolShape},
		{"yieldable runs", "E", yieldable, ToolShape{}, nil},
		{"intent not yieldable", "F", okTraits, ToolShape{Intent: true}, nil},
		{"question concurrent safe", "H", tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes, Defers: tool.DeferQuestion, Group: "g"}, ToolShape{Intent: true}, ErrToolShape},
		{"question serial", "I", tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.No, Defers: tool.DeferQuestion, Group: "g"}, ToolShape{Intent: true}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry[string]()
			if err := r.Register("Dup", "", okTraits, ToolShape{}); err != nil {
				t.Fatal(err)
			}
			err := r.Register(tc.tool, "info", tc.traits, tc.shape)
			if !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("Register = %v, want %v", err, tc.want)
			}
			e, ok := r.Lookup(tc.tool)
			if tc.want == nil && (!ok || e.Info != "info" || e.Shape != tc.shape) {
				t.Fatalf("Lookup = %+v, %v", e, ok)
			}
		})
	}
}

func TestFreeze(t *testing.T) {
	r := NewRegistry[int]()
	if err := r.Register("A", 1, okTraits, ToolShape{}); err != nil {
		t.Fatal(err)
	}
	r.Freeze()
	if err := r.Register("B", 2, okTraits, ToolShape{}); !errors.Is(err, ErrRegistryFrozen) {
		t.Fatalf("Register after Freeze = %v, want ErrRegistryFrozen", err)
	}
	if err := r.Register("A", 1, okTraits, ToolShape{}); !errors.Is(err, ErrDuplicateTool) {
		t.Fatalf("duplicate after Freeze = %v, want ErrDuplicateTool", err)
	}
	if _, ok := r.Lookup("A"); !ok {
		t.Fatal("frozen registry lost A")
	}
	if _, ok := r.Lookup("B"); ok {
		t.Fatal("frozen registry gained B")
	}
}

func TestReadNeedsWorld(t *testing.T) {
	for _, tc := range []struct {
		name string
		args string
		want bool
	}{
		{"space path", `{"file_path":"space:/notes.txt"}`, false},
		{"space nested", `{"file_path":"space:/a/b/c.md"}`, false},
		{"space root", `{"file_path":"space:/"}`, false},
		{"attachment", `{"file_path":"attachment:/n1/0"}`, false},
		// Read refuses these before reaching any World.
		{"retired files scheme", `{"file_path":"files://notes.txt"}`, false},
		{"unknown scheme", `{"file_path":"notes:v2.md"}`, false},
		{"malformed space", `{"file_path":"space://notes.txt"}`, false},
		{"local with colon", `{"file_path":"./notes:v2.md"}`, true},
		{"windows drive", `{"file_path":"C:/Users/a.txt"}`, true},
		{"local absolute", `{"file_path":"/src/a.go"}`, true},
		{"local relative", `{"file_path":"src/a.go"}`, true},
		{"empty path", `{"file_path":""}`, true},
		{"empty args", ``, true},
		{"malformed json", `{bad`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReadNeedsWorld(tc.args); got != tc.want {
				t.Fatalf("ReadNeedsWorld(%q) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}
