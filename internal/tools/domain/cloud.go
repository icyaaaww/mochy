package domain

import (
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/resourceuri"
)

// Names of the cloud tools and of the object tools (old tools.go and
// infra/storage/s3_tools.go).
const (
	ToolCloudPull      = "cloud_pull"
	ToolCloudPush      = "cloud_push"
	ToolCloudTree      = "cloud_tree"
	ToolGetDownloadURL = "get_download_url"
	ToolGetObjectInfo  = "get_object_info"
	ToolDeleteObject   = "delete_object"
)

// IsCloudTool reports whether name is one of the dedicated cloud or object
// tools that operate on the user's cloud space.
func IsCloudTool(name string) bool {
	switch name {
	case ToolCloudPull, ToolCloudPush, ToolCloudTree,
		ToolGetDownloadURL, ToolGetObjectInfo, ToolDeleteObject:
		return true
	default:
		return false
	}
}

// GroupS3 is the object tools' group, which the old system registered
// whenever it had an object store.
const GroupS3 = "s3"

// CloudDir is where cloud_pull puts cloud space files and the prefix cloud_push
// takes off a path to name its cloud destination. AttachmentsDir is the default
// destination for conversation attachments pulled via attachment:/ references
// so cloud_push /cloud never uploads conversation attachments to cloud space.
const (
	CloudDir       = "/cloud"
	AttachmentsDir = "/attachments"
)

// MaxTreeLines bounds cloud_tree's tree, so a huge space stays usable as
// a tool result.
const MaxTreeLines = 2000

// Bulk transfer budgets (old cloud_stream.go, cloud_batch.go):
// BulkConcurrency object-store requests at once, BulkMemory file bytes in
// flight; a world that moves files one at a time moves them in batches of
// BatchBytes, BatchConcurrency batches at once, leaving a user machine's
// request slots for the agent's other calls.
const (
	BulkConcurrency  = 32
	BulkMemory       = 128 << 20
	BatchBytes       = 8 << 20
	BatchConcurrency = 4
)

// SafeCloudPath is the old isSafePath: a path the cloud tools take holds
// no "..".
func SafeCloudPath(p string) bool { return p != "" && !strings.Contains(p, "..") }

// UnsafePathError is the old refusal of a path with "..".
func UnsafePathError(p string) error { return fmt.Errorf("unsafe path: %s", p) }

// FileTooLargeTransfer is the old refusal of a file over the size limit.
func FileTooLargeTransfer(name string, size, limit int64) error {
	return fmt.Errorf("file too large: %s (%d bytes, max %d)", name, size, limit)
}

// PushDest is cloud_push's cloud destination for the environment path src
// when dest is empty: src with /cloud/ taken off, else its last segment.
// A leading '/' never reaches the cloud.
func PushDest(src, dest string) string {
	if dest == "" {
		dest = strings.TrimPrefix(src, CloudDir+"/")
		if dest == src {
			dest = path.Base(src)
		}
	}
	return strings.Trim(dest, "/")
}

// PullRel is where a cloud file at p lands below cloud_pull's dest: its
// path below the pulled prefix, or its name when the prefix is the file.
func PullRel(prefix, p string) string {
	if p == prefix {
		return path.Base(p)
	}
	if prefix == "" {
		return p
	}
	return strings.TrimPrefix(p, prefix+"/")
}

// SafeRel reports whether rel is relative and cannot leave its root.
func SafeRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") {
		return false
	}
	return !slices.Contains(strings.Split(rel, "/"), "..")
}

// ArchiveRel maps an archive entry of a copied root to the path relative to
// it: a directory's archive is rooted at its name, which is taken off; a
// single file's maps to "". An entry outside the root is not ok.
func ArchiveRel(name string, isDir bool) (string, bool) {
	name = strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
	if name == "" || !SafeRel(name) {
		return "", false
	}
	if !isDir {
		return "", true
	}
	_, rel, found := strings.Cut(name, "/")
	if !found {
		return "", false
	}
	rel = path.Clean(rel)
	return rel, SafeRel(rel)
}

// JoinCloud joins a cloud destination and a path relative to it.
func JoinCloud(dest, rel string) string {
	switch {
	case rel == "":
		return dest
	case dest == "":
		return rel
	}
	return dest + "/" + rel
}

// SplitBatches groups items in order into runs of at most BatchBytes; an
// item larger than that runs alone.
func SplitBatches[T any](items []T, size func(T) int64) [][]T {
	var batches [][]T
	var cur []T
	var n int64
	for _, it := range items {
		if len(cur) > 0 && n+size(it) > BatchBytes {
			batches = append(batches, cur)
			cur, n = nil, 0
		}
		cur = append(cur, it)
		n += size(it)
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	return batches
}

// MemWeight is a file's share of the bulk memory budget, capped so a
// single large file can still take the whole budget.
func MemWeight(size int64) int64 { return min(max(size, 1), BulkMemory) }

// HumanSize is the old cloud_tree size.
func HumanSize(bytes int64) string {
	const kb, mb, gb = 1 << 10, 1 << 20, 1 << 30
	switch {
	case bytes >= gb:
		return fmt.Sprintf("%.1f GB", float64(bytes)/gb)
	case bytes >= mb:
		return fmt.Sprintf("%.1f MB", float64(bytes)/mb)
	case bytes >= kb:
		return fmt.Sprintf("%.1f KB", float64(bytes)/kb)
	}
	return fmt.Sprintf("%d B", bytes)
}

// CloudFile is one file cloud_tree draws: its path relative to the
// user's space and its size.
type CloudFile struct {
	Path string
	Size int64
}

type treeNode struct {
	name     string
	isFile   bool
	size     int64
	children map[string]*treeNode
}

// CloudTree is cloud_tree's text: the tree of files below the space root, up to
// depth levels (0: all), folders before files, each by name, capped at
// MaxTreeLines with a note of how many lines it left out, then the count
// and total size.
func CloudTree(files []CloudFile, depth int) (tree string, total int64) {
	root := &treeNode{name: resourceuri.FormatSpace(""), children: map[string]*treeNode{}}
	for _, f := range files {
		total += f.Size
		cur := root
		parts := strings.Split(f.Path, "/")
		for i, part := range parts {
			child, ok := cur.children[part]
			if !ok {
				child = &treeNode{name: part, children: map[string]*treeNode{}}
				cur.children[part] = child
			}
			if i == len(parts)-1 {
				child.isFile, child.size = true, f.Size
			}
			cur = child
		}
	}
	var sb strings.Builder
	sb.WriteString(root.name + "\n")
	renderTree(&sb, root, "", depth, 0)
	return capLines(sb.String(), MaxTreeLines) + fmt.Sprintf("\n%d files, %s total", len(files), HumanSize(total)), total
}

func renderTree(sb *strings.Builder, node *treeNode, prefix string, maxDepth, depth int) {
	if maxDepth > 0 && depth > maxDepth {
		return
	}
	names := make([]string, 0, len(node.children))
	for name := range node.children {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		ca, cb := node.children[a], node.children[b]
		if ca.isFile != cb.isFile {
			if ca.isFile {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	for i, name := range names {
		child := node.children[name]
		connector, childPrefix := "├── ", prefix+"│   "
		if i == len(names)-1 {
			connector, childPrefix = "└── ", prefix+"    "
		}
		if child.isFile {
			fmt.Fprintf(sb, "%s%s%s  (%s)\n", prefix, connector, name, HumanSize(child.size))
			continue
		}
		fmt.Fprintf(sb, "%s%s%s/\n", prefix, connector, name)
		renderTree(sb, child, childPrefix, maxDepth, depth+1)
	}
}

// capLines keeps the first n lines of s and notes how many it dropped.
func capLines(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "") + fmt.Sprintf("... %d more lines (narrow with path or depth)\n", len(lines)-n)
}

// TransferDetails is the old details text: the first maxDetails files
// sorted, then how many more there were.
func TransferDetails(details []string, total int) string {
	if len(details) < total {
		details = append(details, fmt.Sprintf("... and %d more", total-len(details)))
	}
	slices.Sort(details)
	return strings.Join(details, "\n")
}

// MaxDetails is how many files a transfer names.
const MaxDetails = 20

// extTypes are the media types the old cloud tools named a file by its
// extension; any other file is sniffed.
var extTypes = map[string]string{
	".pdf": "application/pdf", ".json": "application/json", ".csv": "text/csv", ".txt": "text/plain",
	".html": "text/html", ".htm": "text/html", ".xml": "application/xml", ".zip": "application/zip",
	".tar": "application/x-tar", ".gz": "application/gzip", ".gzip": "application/gzip", ".png": "image/png",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".svg": "image/svg+xml",
	".mp3": "audio/mpeg", ".mp4": "video/mp4", ".webm": "video/webm", ".py": "text/x-python",
	".go": "text/x-go", ".js": "text/javascript", ".ts": "text/typescript", ".md": "text/markdown",
	".yaml": "text/yaml", ".yml": "text/yaml",
}

// UploadMediaType is the media type a pushed file is stored with: by its
// extension, else sniffed from its bytes, else octet-stream.
func UploadMediaType(name string, data []byte) string {
	if mt, ok := extTypes[strings.ToLower(path.Ext(name))]; ok {
		return mt
	}
	if len(data) > 0 {
		return http.DetectContentType(data)
	}
	return "application/octet-stream"
}
