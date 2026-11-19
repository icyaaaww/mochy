package domain

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Each derived set must stay exactly these until a kind is deliberately
// changed; a change here is a contract change for the frontend's types.ts too.
var expectedSets = map[string][]string{
	// What an upload may carry.
	"client": {"client_snapshot", "ui_action", "stream_open", "stream_response", "stream_chunk", "stream_end",
		"stream_identity", "api_request", "api_response", "recording_paused", "recording_error"},
	// Content-free notices; they make a recording incomplete.
	"marker": {"recording_paused", "recording_error"},
	// has_error (a client turn also has one when stream_end carries run_error).
	"error": {"llm_error"},
	// Uploaded only as the turn's own GET /api/v1/sessions/{id}.
	"session_read": {"api_request", "api_response"},
	// Everything the transport records.
	"server": {"provider_config",
		"llm_request", "llm_request_body", "llm_request_body_end", "llm_response", "llm_response_body", "llm_response_body_end", "llm_error",
		"recording_error"},
}

var properties = map[string]func(KindSpec) bool{
	"client":       func(s KindSpec) bool { return s.Client },
	"server":       func(s KindSpec) bool { return s.Server },
	"marker":       func(s KindSpec) bool { return s.Marker },
	"error":        func(s KindSpec) bool { return s.Error },
	"session_read": func(s KindSpec) bool { return s.SessionRead },
}

func derived(has func(KindSpec) bool) []string {
	var out []string
	for kind, spec := range kinds {
		if has(spec) {
			out = append(out, kind)
		}
	}
	slices.Sort(out)
	return out
}

func TestKindTableDerivesTheSetsItReplaced(t *testing.T) {
	if len(properties) != len(expectedSets) {
		t.Fatal("every KindSpec property needs its expected set")
	}
	for name, has := range properties {
		want := slices.Sorted(slices.Values(expectedSets[name]))
		if got := derived(has); !slices.Equal(got, want) {
			t.Errorf("%s kinds = %v, want %v", name, got, want)
		}
	}
}

func TestKindTableIsTheWholeVocabulary(t *testing.T) {
	// Every kind is recorded by someone, and client-only properties stay on
	// client kinds.
	for kind, spec := range kinds {
		if !spec.Client && !spec.Server {
			t.Errorf("%s is recorded by neither end", kind)
		}
		if (spec.Marker || spec.SessionRead) && !spec.Client {
			t.Errorf("%s: markers and session reads are upload rules, but it is not a client kind", kind)
		}
	}
	// Every Kind* constant has a spec and every spec a constant, with no two
	// constants spelling the same kind.
	file, err := parser.ParseFile(token.NewFileSet(), "kind.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	constants := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			v := spec.(*ast.ValueSpec)
			for i, name := range v.Names {
				if !strings.HasPrefix(name.Name, "Kind") {
					continue
				}
				value, err := strconv.Unquote(v.Values[i].(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				if other, dup := constants[value]; dup {
					t.Errorf("%s and %s both spell %q", other, name.Name, value)
				}
				constants[value] = name.Name
			}
		}
	}
	if got, want := slices.Sorted(maps.Keys(constants)), slices.Sorted(maps.Keys(kinds)); !slices.Equal(got, want) {
		t.Errorf("constants %v, table %v", got, want)
	}
}

func TestUnregisteredKindHasNoProperty(t *testing.T) {
	for _, kind := range []string{"", "made_up", "LLM_REQUEST", "llm_request ", "stream_chunk_end"} {
		if spec := KindOf(kind); spec != (KindSpec{}) {
			t.Errorf("KindOf(%q) = %+v, want zero", kind, spec)
		}
	}
}
