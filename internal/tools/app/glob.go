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
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// ToolGlob is the name of the file name search tool.
const ToolGlob = domain.ToolGlob

// globDesc is 5c7889d tools.go:137-141 verbatim, with the saved-output note.
const globDesc = `Fast file pattern matching tool that works with any codebase size.
- Supports glob patterns like "**/*.js" or "src/**/*.ts"
- Returns matching file paths sorted by modification time
- Use this tool when you need to find files by name patterns
- When you are doing an open ended search that may require multiple rounds of globbing and grepping, use the Agent tool instead` + domain.SpillNote

var errPatternRequired = errors.New("pattern is required")

func globFiles(cloud CloudSpace) toolrt.Tool {
	return fn{
		info: info(ToolGlob, globDesc, map[string]*schema.ParameterInfo{
			"pattern": str("The glob pattern to match files against"),
			"path": str("The directory to search in. If not specified the current working directory will be used. " +
				"IMPORTANT: Omit this field to use the default directory. DO NOT enter 'undefined' or 'null' - simply omit it " +
				"for the default behavior. Must be a valid directory path if provided."),
		}, "pattern"),
		traits: pure(GroupFS, tool.Yes, tool.Needs{}),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, error) {
			var a domain.GlobArgs
			if err := decode(args, &a); err != nil {
				return "", err
			}
			if a.Pattern == "" {
				return "", errPatternRequired
			}
			if spaceGlob(a) {
				return globCloud(ctx, cloud, sc, a)
			}
			for _, p := range []string{a.Pattern, a.Path} {
				if _, err := worldPath(p); err != nil {
					return "", err
				}
			}
			if !sc.PathPolicy.AllowsSpace(toolrt.PathSpaceWorld) {
				return "", fmt.Errorf("%w: world paths are outside run policy", toolrt.ErrPathDenied)
			}
			fsys, err := worldFS(sc)
			if err != nil {
				return "", err
			}
			files, truncated, err := glob(ctx, fsys, sc.PathPolicy, a)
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
func glob(ctx context.Context, fsys execenv.FS, policy *toolrt.PathPolicy, a domain.GlobArgs) ([]string, bool, error) {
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
	if err := policy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, root.Path); err != nil {
		return nil, false, err
	}
	var hits []globHit
	if err := walk(ctx, fsys, policy, root, "", m, &hits); err != nil {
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
func walk(ctx context.Context, fsys execenv.FS, policy *toolrt.PathPolicy, dir execenv.Target, rel string, m domain.GlobMatcher, hits *[]globHit) error {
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
			if policy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, sub.Path) != nil {
				continue
			}
			if err := walk(ctx, fsys, policy, sub, r, m, hits); err != nil {
				return err
			}
		case m.Match(r):
			if policy.Check(toolrt.PathSpaceWorld, toolrt.PathRead, path.Join(dir.Path, e.Name)) != nil {
				continue
			}
			*hits = append(*hits, globHit{rel: r, mtime: e.ModTime})
		}
	}
	return nil
}

var errGlobLimit = errors.New("cloud glob limit reached")

// cloudGlobMaxScan caps how many metadata entries one cloud Glob inspects
// across paginated Space.Walk calls before stopping early.
const cloudGlobMaxScan = 10_000

// parseCloudDir validates a cloud directory key ("", "/", or a clean relative
// prefix without dot segments or empty interior segments).
func parseCloudDir(key string) (filesdomain.Path, error) {
	return filesdomain.ParseDir(strings.TrimPrefix(key, "/"))
}

// checkCloudNotFile rejects a cloud path that names only a file (with no
// entries below it) when used as a search directory.
func checkCloudNotFile(ctx context.Context, space CloudSpace, owner kernel.OwnerID, p filesdomain.Path, display string) error {
	if p.IsRoot() {
		return nil
	}
	var sawExact, sawChild bool
	err := space.Walk(ctx, owner, p, func(e filesdomain.EntryView) error {
		if e.Path == p {
			sawExact = true
			return nil
		}
		sawChild = true
		return errGlobLimit
	})
	if err != nil && !errors.Is(err, errGlobLimit) {
		return err
	}
	if sawExact && !sawChild {
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return fmt.Errorf("Path is not a directory: %s", display)
	}
	return nil
}

// spaceGlob reports whether a Glob searches the space: its pattern or its
// path is a space reference.
func spaceGlob(a domain.GlobArgs) bool {
	if _, ok := resourceuri.CutSpace(a.Pattern); ok {
		return true
	}
	ref, err := resourceuri.Parse(a.Path)
	return err == nil && ref.Kind == resourceuri.KindSpace
}

// spaceDir is the space directory a space reference names, as a search
// directory.
func spaceDir(raw string) (filesdomain.Path, error) {
	ref, err := resourceuri.Parse(raw)
	switch {
	case err != nil:
		return filesdomain.Path{}, err
	case ref.Kind != resourceuri.KindSpace:
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return filesdomain.Path{}, fmt.Errorf("A space:/ pattern searches the space; the path must be a space:/ reference too, not %q", raw)
	}
	return parseCloudDir(ref.Path)
}

// globCloud matches files in the owner's space using bounded paginated
// metadata enumeration via Space.Walk (zero object-store GETs).
func globCloud(ctx context.Context, space CloudSpace, sc toolrt.Scope, a domain.GlobArgs) (string, error) {
	if space == nil {
		return "", errCloudUnavailable
	}
	dirKey, pattern, ok, err := domain.SpaceGlob(a.Pattern)
	if err != nil {
		return "", fmt.Errorf("glob search failed: %w", err)
	}
	if ok && a.Path != "" {
		explicitDir, err := spaceDir(a.Path)
		if err != nil {
			return "", fmt.Errorf("glob search failed: %w", err)
		}
		if err := sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, explicitDir.String()); err != nil {
			return "", err
		}
		if err := checkCloudNotFile(ctx, space, sc.Owner, explicitDir, a.Path); err != nil {
			return "", err
		}
	}
	if !ok {
		ref, err := resourceuri.Parse(a.Path)
		if err != nil {
			return "", err
		}
		if _, err := worldPath(a.Pattern); err != nil {
			return "", err
		}
		dirKey, pattern = ref.Path, a.Pattern
	}
	dirPath, err := parseCloudDir(dirKey)
	if err != nil {
		return "", fmt.Errorf("glob search failed: %w", err)
	}
	if err := sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, dirPath.String()); err != nil {
		return "", err
	}
	m, err := domain.NewGlobMatcher(domain.ExpandBraces(pattern))
	if err != nil {
		return "", fmt.Errorf("glob search failed: %w", err)
	}

	var (
		hits         []globHit
		scanned      int
		truncated    bool
		sawExactFile bool
		sawChild     bool
	)
	prefix := ""
	if !dirPath.IsRoot() {
		prefix = dirPath.String() + "/"
	}
	walkErr := space.Walk(ctx, sc.Owner, dirPath, func(e filesdomain.EntryView) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !dirPath.IsRoot() && e.Path == dirPath {
			sawExactFile = true
			return nil
		}
		sawChild = true
		scanned++
		if scanned > cloudGlobMaxScan {
			truncated = true
			return errGlobLimit
		}
		if err := sc.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, e.Path.String()); err != nil {
			return nil
		}
		rel := e.Path.String()
		if prefix != "" {
			rel = strings.TrimPrefix(rel, prefix)
		}
		if m.Match(rel) {
			hits = append(hits, globHit{rel: e.Path.String(), mtime: e.Modified})
			if len(hits) > domain.GlobMaxResults {
				truncated = true
				return errGlobLimit
			}
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errGlobLimit) {
		return "", fmt.Errorf("glob search failed: %w", walkErr)
	}
	if sawExactFile && !sawChild {
		disp := a.Path
		if disp == "" {
			disp = resourceuri.FormatSpace(dirPath.String())
		}
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return "", fmt.Errorf("Path is not a directory: %s", disp)
	}
	slices.SortFunc(hits, func(x, y globHit) int {
		return cmp.Or(x.mtime.Compare(y.mtime), strings.Compare(x.rel, y.rel))
	})
	if len(hits) > domain.GlobMaxResults {
		truncated = true
		hits = hits[:domain.GlobMaxResults]
	}
	if len(hits) == 0 && truncated {
		return "No files found\n(Results are truncated after scanning the cloud metadata limit. Consider using a more specific path or pattern.)", nil
	}
	files := make([]string, 0, len(hits))
	for _, h := range hits {
		files = append(files, resourceuri.FormatSpace(h.rel))
	}
	return domain.GlobText(files, truncated), nil
}
