package domain

import (
	"encoding/json"
	"strings"
)

// FilesScheme prefixes a reference to an object in the user's cloud space.
const FilesScheme = "files://"

// FileRef is a path the model named: a cloud-space object key when Cloud,
// otherwise a path in the World.
type FileRef struct {
	Cloud bool
	Key   string // cloud object key
	Path  string // world path
}

// ResolveRef decides by the prefix alone.
func ResolveRef(path string) FileRef {
	if key, ok := strings.CutPrefix(path, FilesScheme); ok {
		return FileRef{Cloud: true, Key: key}
	}
	return FileRef{Path: path}
}

// ReadNeedsWorld reports whether a Read call with JSON arguments args targets
// the environment's World rather than the cloud file space. Malformed JSON or
// a missing file_path defaults to true (fail-closed).
func ReadNeedsWorld(args string) bool {
	var a ReadArgs
	if err := json.Unmarshal([]byte(CallArgs(args)), &a); err != nil {
		return true
	}
	return !ResolveRef(a.FilePath).Cloud
}
