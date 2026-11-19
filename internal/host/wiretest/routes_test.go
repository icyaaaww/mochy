package wiretest

import (
	"context"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/host/wire"
)

type frontendRoute struct {
	pattern string
	missing bool
}

func frontendRouteEntries(t *testing.T) []frontendRoute {
	t.Helper()
	raw, err := os.ReadFile("../compat/testdata/frontend-routes.txt")
	if err != nil {
		t.Fatal(err)
	}
	var routes []frontendRoute
	for line := range strings.SplitSeq(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pattern, caller, ok := strings.Cut(line, " | ")
		if !ok || caller == "" {
			t.Fatalf("route lacks caller or compatibility-only reason: %q", line)
		}
		routes = append(routes, frontendRoute{pattern, strings.HasPrefix(caller, "expected-missing:")})
	}
	return routes
}

func frontendRoutes(t *testing.T) []string {
	t.Helper()
	var routes []string
	for _, r := range frontendRouteEntries(t) {
		if !r.missing {
			routes = append(routes, r.pattern)
		}
	}
	return routes
}

func TestCompatibilityRouteLedger(t *testing.T) {
	var got []string
	err := filepath.WalkDir("../compat", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(gotoken.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle" {
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != gotoken.STRING {
				return true
			}
			pattern, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(pattern, " /v1/") {
				got = append(got, pattern)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := frontendRoutes(t)
	if !slices.Equal(got, want) {
		t.Fatalf("registered routes:\n%s\nledger:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var pathParameter = regexp.MustCompile(`\{[^}]+\}`)

func samplePath(pattern string) (method, path string) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		method, path = http.MethodGet, pattern
	}
	path = strings.ReplaceAll(path, "{$}", "")
	return method, pathParameter.ReplaceAllString(path, "unknown")
}

// Once a streaming handler has flushed a frame, the caller disconnects.
type disconnectWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w disconnectWriter) Flush() { w.ResponseRecorder.Flush(); w.cancel() }

func TestOldFrontendRoutesAllServed(t *testing.T) {
	rt := assemble(t, sqliteDB(t))
	for _, route := range frontendRouteEntries(t) {
		pattern := route.pattern
		t.Run(pattern, func(t *testing.T) {
			method, path := samplePath(pattern)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, method, "/api"+path, strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			rt.Handler().ServeHTTP(disconnectWriter{rec, cancel}, req)
			fallback := rec.Code == http.StatusNotFound && strings.TrimSpace(rec.Body.String()) == `{"code":"NOT_FOUND","error":"not found"}`
			if fallback != route.missing {
				t.Fatalf("%s: fallback %t, expected missing %t", pattern, fallback, route.missing)
			}
		})
	}
}

func TestEveryRouteNeedsAuth(t *testing.T) {
	rt := assemble(t, sqliteDB(t))
	var patterns []string
	for _, p := range frontendRoutes(t) {
		m, path := samplePath(p)
		patterns = append(patterns, m+" /api"+path)
	}
	h := http.NotFoundHandler()
	entries := wire.Entries{Run: h, Conversation: h, Execution: h, ExecutionEvents: h, Inbox: h, Environment: h, Agent: h, Model: h, Usage: h, Tools: h, Activity: h, ActivityEvents: h}
	for _, m := range entries.Mounts() {
		method, path := samplePath(m.Pattern)
		patterns = append(patterns, method+" "+path)
	}
	for _, pattern := range patterns {
		t.Run(pattern, func(t *testing.T) {
			method, path := samplePath(pattern)
			for _, credential := range []string{"absent", "wrong bearer", "query token"} {
				t.Run(credential, func(t *testing.T) {
					target := path
					if credential == "query token" {
						target += "?launch_token=" + token + "&token=" + token
					}
					// A stream that wrongly opens ends at its first frame, so a
					// route that lets this request in fails the status check
					// instead of holding the test.
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					req := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader("{}"))
					if credential == "wrong bearer" {
						req.Header.Set("Authorization", "Bearer wrong")
					}
					rec := httptest.NewRecorder()
					rt.Handler().ServeHTTP(disconnectWriter{rec, cancel}, req)
					if rec.Code != http.StatusUnauthorized {
						t.Fatalf("%s = %d %s", pattern, rec.Code, rec.Body.String())
					}
				})
			}
		})
	}
}
