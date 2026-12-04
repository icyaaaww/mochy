package execenv

import (
	"fmt"
	"io/fs"
	"syscall"
)

// rootStatAfterPublish is true on Unix platforms where an open file can remain
// open across Rename/Link/Remove so fstat observes post-publish ctime.
const rootStatAfterPublish = true

// rootMetaVersion identifies a large regular file from its stat metadata
// without reading its bytes. Including ctime catches in-place same-size
// overwrites even when mtime is restored.
func rootMetaVersion(fi fs.FileInfo) Version {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		return Version(fmt.Sprintf("m:%d:%d:%d:%d:%d",
			st.Dev, st.Ino, fi.Size(), fi.ModTime().UnixNano(), st.Ctimespec.Nano()))
	}
	return Version(fmt.Sprintf("m:%d:%d", fi.Size(), fi.ModTime().UnixNano()))
}
