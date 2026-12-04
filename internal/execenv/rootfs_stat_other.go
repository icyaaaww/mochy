//go:build !darwin && !linux

package execenv

import (
	"fmt"
	"io/fs"
)

// rootStatAfterPublish is false where open files cannot be renamed or unlinked
// (such as Windows). rootMetaVersion uses size and mtime, which publish does
// not alter, so fstat before close matches post-publish Stat.
const rootStatAfterPublish = false

// rootMetaVersion identifies a large regular file from its stat metadata
// without reading its bytes.
func rootMetaVersion(fi fs.FileInfo) Version {
	return Version(fmt.Sprintf("m:%d:%d", fi.Size(), fi.ModTime().UnixNano()))
}
