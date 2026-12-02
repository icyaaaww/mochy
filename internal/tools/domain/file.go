package domain

import (
	"encoding/json"
	"strings"

	"github.com/mochyai/mochy/internal/resourceuri"
)

// Names of the file tools that take a space reference besides Read.
const (
	ToolWrite = "Write"
	ToolEdit  = "Edit"
	ToolGlob  = "Glob"
)

// fileCallArgs are the path arguments of Read, Write, Edit and Glob.
type fileCallArgs struct {
	FilePath string `json:"file_path"`
	Pattern  string `json:"pattern"`
	Path     string `json:"path"`
}

// FileCallNeedsWorld reports whether a call of the file tool name with JSON
// arguments args reaches a native path of the environment's World: Read,
// Write and Edit by file_path, Glob by pattern and path. A space or
// attachment reference does not, and neither does one the tool refuses
// before reaching the World. Any other tool reports false; malformed JSON
// reports true (fail-closed).
func FileCallNeedsWorld(name, args string) bool {
	if name != ToolRead && name != ToolWrite && name != ToolEdit && name != ToolGlob {
		return false
	}
	var a fileCallArgs
	if err := json.Unmarshal([]byte(CallArgs(args)), &a); err != nil {
		return true
	}
	if name != ToolGlob {
		return native(a.FilePath)
	}
	if _, ok := resourceuri.CutSpace(a.Pattern); ok {
		return false
	}
	return native(a.Pattern) && (a.Path == "" || native(a.Path))
}

// native reports whether raw is a native path rather than a reference or
// an error.
func native(raw string) bool {
	p, err := resourceuri.Parse(raw)
	return err == nil && p.Kind == resourceuri.KindPath
}

// SpaceGlob splits a Glob pattern written as a space reference into the
// directory its static leading segments name and the glob below it; dir is
// a space path, "" for the root. ok is false when the pattern is not a
// space reference; err reports a directory the space grammar refuses. The
// glob part is matched against file names as they are, unescaped.
func SpaceGlob(pattern string) (dir, rel string, ok bool, err error) {
	rest, ok := resourceuri.CutSpace(pattern)
	switch {
	case !ok, rest == "":
		return "", "", ok, nil
	case strings.HasSuffix(rest, "/") && !strings.ContainsAny(rest, "*?[{"):
		dir = strings.TrimSuffix(rest, "/")
	default:
		dir, rel = GlobBaseDir(rest)
	}
	if dir == "" || dir == "." {
		return "", rel, true, nil
	}
	p, err := resourceuri.Parse(resourceuri.FormatSpace("") + dir + "/")
	if err != nil {
		return "", "", true, err
	}
	return p.Path, rel, true, nil
}
