package domain

import "strings"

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
