package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// ToolGrep is the name of the content search tool.
const ToolGrep = "Grep"

const maxSearchOutput = 2 << 20

// grepDesc is 5c7889d grep.go:24-32 with Shell for exec_command and the
// saved-output note.
const grepDesc = `A powerful search tool built on ripgrep

  Usage:
  - ALWAYS use Grep for search tasks. NEVER invoke ` + "`grep`" + ` or ` + "`rg`" + ` as an ` + domain.ToolShell + ` command. The Grep tool has been optimized for correct permissions and access.
  - Supports full regex syntax (e.g., "log.*Error", "function\s+\w+")
  - Filter files with glob parameter (e.g., "*.js", "**/*.tsx") or type parameter (e.g., "js", "py", "rust")
  - Output modes: "content" shows matching lines, "files_with_matches" shows only file paths (default), "count" shows match counts
  - Pattern syntax: Uses ripgrep (not grep) - literal braces need escaping (use ` + "`interface\\{\\}`" + ` to find ` + "`interface{}`" + ` in Go code)
  - Multiline matching: By default patterns match within single lines only. For cross-line patterns like ` + "`struct \\{[\\s\\S]*?field`" + `, use ` + "`multiline: true`" + `
` + domain.SpillNote

func grepParams() map[string]*schema.ParameterInfo {
	needsContent := " Requires output_mode: \"content\", ignored otherwise."
	return map[string]*schema.ParameterInfo{
		"pattern": str("The regular expression pattern to search for in file contents"),
		"path":    str("File or directory to search in (rg PATH). Defaults to current working directory."),
		"glob":    str(`Glob pattern to filter files (e.g. "*.js", "*.{ts,tsx}") - maps to rg --glob`),
		"type": str("File type to search (rg --type). Common types: js, py, rust, go, java, etc. " +
			"More efficient than include for standard file types."),
		"output_mode": {Type: schema.String, Enum: []string{domain.GrepContent, domain.GrepFiles, domain.GrepCount},
			Desc: `Output mode: "content" shows matching lines (supports -A/-B/-C context, -n line numbers, head_limit), ` +
				`"files_with_matches" shows file paths (supports head_limit), "count" shows match counts (supports head_limit). ` +
				`Defaults to "files_with_matches".`},
		"-B":      integer("Number of lines to show before each match (rg -B)." + needsContent),
		"-A":      integer("Number of lines to show after each match (rg -A)." + needsContent),
		"-C":      integer("Alias for context."),
		"context": integer("Number of lines to show before and after each match (rg -C)." + needsContent),
		"-n":      boolean("Show line numbers in output (rg -n)." + needsContent + " Defaults to true."),
		"-i":      boolean("Case insensitive search (rg -i)"),
		"head_limit": integer(`Limit output to first N lines/entries, equivalent to "| head -N". Works across all output modes: ` +
			`content (limits output lines), files_with_matches (limits file paths), count (limits count entries). Defaults to 250 ` +
			`when unspecified. Pass 0 for unlimited (use sparingly -- large result sets waste context).`),
		"offset": integer(`Skip first N lines/entries before applying head_limit, equivalent to "| tail -n +N | head -N". ` +
			`Works across all output modes. Defaults to 0.`),
		"multiline": boolean("Enable multiline mode where . matches newlines and patterns can span lines " +
			"(rg -U --multiline-dotall). Default: false."),
	}
}

func grepFiles() toolrt.Tool {
	return fn{
		info:   info(ToolGrep, grepDesc, grepParams(), "pattern"),
		traits: pure(GroupFS, tool.Yes, tool.Needs{World: true}),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			var a domain.GrepArgs
			if err := decode(args, &a); err != nil {
				return "", err
			}
			if a.Pattern == "" {
				return "", errPatternRequired
			}
			dir, err := searchDir(ctx, sc, a.Path)
			if err != nil {
				return "", err
			}
			out, cut, err := grep(ctx, sc, a, dir)
			if err != nil {
				return "", err
			}
			return domain.GrepText(a, out, cut), nil
		},
	}
}

// errGrepSpace refuses a space reference in Grep and points the model at
// copying the directory into the active environment with cloud_pull first.
//
//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
var errGrepSpace = fmt.Errorf("Grep only searches files inside the active environment, not the space. "+
	"Use %s to copy the space directory into the environment, then run Grep on the copied path.", domain.ToolCloudPull)

// searchDir is path as the World's processes see it: relative to the
// World root, where they start.
func searchDir(ctx context.Context, sc toolrt.Scope, p string) (string, error) {
	if ref, err := resourceuri.Parse(p); err == nil && ref.Kind == resourceuri.KindSpace {
		return "", errGrepSpace
	}
	p, err := worldPath(p)
	if err != nil {
		return "", err
	}
	if !sc.PathPolicy.AllowsSpace(toolrt.PathSpaceWorld) {
		return "", fmt.Errorf("%w: world paths are outside run policy", toolrt.ErrPathDenied)
	}
	if sc.World == nil {
		return "", domain.ErrNeedsWorld
	}
	if p == "" {
		if sc.PathPolicy != nil && len(sc.PathPolicy.AllowOnly) > 0 {
			t, err := sc.World.FS().Resolve(ctx, ".")
			if err != nil {
				return "", err
			}
			if err := sc.PathPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, t.Path); err != nil {
				return "", err
			}
		}
		return ".", nil
	}
	t, err := sc.World.FS().Resolve(ctx, p)
	if err != nil {
		return "", err
	}
	if err := sc.PathPolicy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, t.Path); err != nil {
		return "", err
	}
	if t.DisplayPath == "" {
		return ".", nil
	}
	return t.DisplayPath, nil
}

// grep searches where the World's files are. A World that searches on its
// own host (a user's machine) gets the query; any other runs rg in a
// process, without a shell, and grep where rg is not installed (127).
// Their output is merged, so messages about unreadable files are
// suppressed and any other output on a failing exit is an error.
func grep(ctx context.Context, sc toolrt.Scope, a domain.GrepArgs, dir string) (string, bool, error) {
	if s, ok := sc.World.FS().(execenv.Searcher); ok {
		res, err := s.Grep(ctx, domain.GrepQuery(a, dir))
		if !errors.Is(err, execenv.ErrUnsupported) {
			if err != nil {
				return "", false, fmt.Errorf("search failed: %w", err)
			}
			return res.Output, res.Truncated, nil
		}
	}
	rg := append([]string{"rg", "--no-messages"}, domain.RgArgv(a, dir)...)
	out, e, cut, err := runOnce(ctx, sc, "grep-", execenv.Cmd{Argv: rg})
	if err == nil && e.Code == 127 {
		out, e, cut, err = runOnce(ctx, sc, "grepf-", execenv.Cmd{Argv: domain.GrepFallbackArgv(a, dir)})
	}
	if err != nil {
		return "", false, err
	}
	switch {
	case e.Signal != "" || e.Lost || e.Aborted:
		return "", false, errors.New("search did not finish")
	case e.Code == 0, e.Code == 1 && out == "":
		return out, cut, nil
	case e.Code == 2 && out != "" && !strings.HasPrefix(out, "rg:") && !strings.HasPrefix(out, "grep:"):
		return out, cut, nil // some files could not be read; the matches found still count
	}
	msg := strings.TrimSpace(out)
	if msg == "" {
		msg = fmt.Sprintf("exit code %d", e.Code)
	}
	return "", false, fmt.Errorf("search failed: %s", msg)
}

// runOnce runs a short command to completion and releases it, keeping at
// most maxSearchOutput bytes cut at a line; cut reports a cut. Its key
// derives from the exec, so a redispatch reads the same run.
func runOnce(ctx context.Context, sc toolrt.Scope, prefix string, c execenv.Cmd) (string, execenv.Exit, bool, error) {
	p := sc.World.Process()
	key := execenv.StartKey(prefix + string(sc.Exec))
	if err := p.Start(ctx, key, c); err != nil {
		return "", execenv.Exit{}, false, err
	}
	defer release(ctx, p, key)
	var out strings.Builder
	var off int64
	cut := false
	for {
		c, err := p.Read(ctx, key, off, 1<<16)
		if err != nil {
			return "", execenv.Exit{}, false, err
		}
		room := maxSearchOutput - out.Len()
		cut = cut || len(c.Data) > room
		out.Write(c.Data[:min(len(c.Data), max(room, 0))])
		off = c.Next
		if c.Exit != nil {
			s := out.String()
			if cut {
				s = s[:strings.LastIndexByte(s, '\n')+1]
			}
			return s, *c.Exit, cut, nil
		}
	}
}

// release drops a finished process (a search, a command whose result is
// durable) in the background: the call's end, a stopped run's too, does
// not wait for the world to reap it, which a silent machine connection
// holds for up to 30s (main #160). A failure, a panic in the world's
// Release too, is only logged; a machine that is offline gets the release
// on its next connection.
func release(ctx context.Context, p execenv.Process, key execenv.StartKey) {
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), domain.ReleaseTimeout)
		defer cancel()
		if err := recovered(func() error { return p.Release(ctx, key) }); err != nil {
			slog.Warn("tools: release a process", "key", key, "err", err)
		}
	}()
}
