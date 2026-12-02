package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// ToolGlob is the name of the file name search tool.
const ToolGlob = "Glob"

// globDesc is 5c7889d tools.go:137-141 verbatim, with the saved-output note.
const globDesc = `Fast file pattern matching tool that works with any codebase size.
- Supports glob patterns like "**/*.js" or "src/**/*.ts"
- Returns matching file paths sorted by modification time
- Use this tool when you need to find files by name patterns
- When you are doing an open ended search that may require multiple rounds of globbing and grepping, use the Agent tool instead` + domain.SpillNote

var errPatternRequired = errors.New("pattern is required")

func globFiles() toolrt.Tool {
	return fn{
		info: info(ToolGlob, globDesc, map[string]*schema.ParameterInfo{
			"pattern": str("The glob pattern to match files against"),
			"path": str("The directory to search in. If not specified the current working directory will be used. " +
				"IMPORTANT: Omit this field to use the default directory. DO NOT enter 'undefined' or 'null' - simply omit it " +
				"for the default behavior. Must be a valid directory path if provided."),
		}, "pattern"),
		traits: pure(GroupFS, tool.Yes, tool.Needs{World: true}),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			var a domain.GlobArgs
			if err := decode(args, &a); err != nil {
				return "", err
			}
			if a.Pattern == "" {
				return "", errPatternRequired
			}
			fsys, err := worldFS(sc)
			if err != nil {
				return "", err
			}
			files, truncated, err := glob(ctx, fsys, a)
			if err != nil {
				return "", err
			}
			return domain.GlobText(files, truncated), nil
		},
	}
}

// globHit is a matched file: its path relative to the world root and its
// modification time.
type globHit struct {
	rel   string
	mtime time.Time
}

// glob lists the regular files under the search directory that match,
// oldest first, at most GlobMaxResults. It reads the World's file system
// only: no ignore files, hidden files included, symlinks not followed.
func glob(ctx context.Context, fsys execenv.FS, a domain.GlobArgs) ([]string, bool, error) {
	dir, pattern := a.Path, a.Pattern
	if base, rel, ok := domain.AbsGlob(pattern); ok {
		// The pattern names its own search root; an explicit path must
		// still be a directory.
		if a.Path != "" {
			if _, err := searchRoot(ctx, fsys, a.Path); err != nil {
				return nil, false, err
			}
		}
		dir, pattern = base, rel
	}
	if dir == "" {
		dir = "."
	}
	m, err := domain.NewGlobMatcher(domain.ExpandBraces(pattern))
	if err != nil {
		return nil, false, fmt.Errorf("glob search failed: %w", err)
	}
	root, err := searchRoot(ctx, fsys, dir)
	if err != nil {
		return nil, false, err
	}
	var hits []globHit
	if err := walk(ctx, fsys, root, "", m, &hits); err != nil {
		return nil, false, fmt.Errorf("glob search failed: %w", err)
	}
	slices.SortFunc(hits, func(x, y globHit) int {
		return cmp.Or(x.mtime.Compare(y.mtime), strings.Compare(x.rel, y.rel))
	})
	truncated := len(hits) > domain.GlobMaxResults
	hits = hits[:min(len(hits), domain.GlobMaxResults)]
	files := make([]string, 0, len(hits))
	for _, h := range hits {
		files = append(files, path.Join(root.DisplayPath, h.rel))
	}
	return files, truncated, nil
}

// searchRoot is the directory dir, as the model named it, which a search
// starts in: it must exist and be a directory, and any other failure of
// asking is returned as it is.
func searchRoot(ctx context.Context, fsys execenv.FS, dir string) (execenv.Target, error) {
	dir, err := worldPath(dir)
	if err != nil {
		return execenv.Target{}, err
	}
	root, err := fsys.Resolve(ctx, dir)
	if err != nil {
		return execenv.Target{}, fmt.Errorf("glob search failed: %w", err)
	}
	info, err := fsys.Stat(ctx, root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		cwd, err := fsys.Resolve(ctx, ".")
		if err != nil {
			return execenv.Target{}, err
		}
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return execenv.Target{}, fmt.Errorf("Directory does not exist: %s. Note: your current working directory is %s.", dir, cwd.Path)
	case err != nil:
		return execenv.Target{}, err
	case !info.IsDir:
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return execenv.Target{}, fmt.Errorf("Path is not a directory: %s", dir)
	}
	return root, nil
}

// walk visits dir depth first and collects the regular files whose path
// relative to the search root, rel, matches. An unreadable subdirectory is
// skipped, as rg skips it.
func walk(ctx context.Context, fsys execenv.FS, dir execenv.Target, rel string, m domain.GlobMatcher, hits *[]globHit) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ents, err := fsys.ReadDir(ctx, dir)
	if err != nil {
		if rel == "" {
			return err
		}
		return nil
	}
	for _, e := range ents {
		r := path.Join(rel, e.Name)
		switch {
		case e.Mode&fs.ModeSymlink != 0, !e.IsDir && !e.Mode.IsRegular():
			continue
		case e.IsDir:
			sub, err := fsys.Resolve(ctx, path.Join(dir.DisplayPath, e.Name))
			if err != nil {
				continue
			}
			if err := walk(ctx, fsys, sub, r, m, hits); err != nil {
				return err
			}
		case m.Match(r):
			*hits = append(*hits, globHit{rel: r, mtime: e.ModTime})
		}
	}
	return nil
}
