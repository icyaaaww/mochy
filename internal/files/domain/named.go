package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
)

const (
	// maxBlobKeyLen and maxBlobSegmentLen match the blob key rules so every
	// named attachment key is accepted by every blob provider.
	maxBlobKeyLen     = 512
	maxBlobSegmentLen = 80
	// stepAsideRoom reserves room for "/<id>" when a taken key steps aside.
	stepAsideRoom = 27
	maxExtLen     = 16
)

// NamedKey is the key of an upload through the server, the old
// ctxutil.UserScopedS3KeyWithPath: u/<owner>/<dir>/<name>, every segment
// cleaned by CleanName and dropped when nothing is left of it, and the
// name falling back to "file". Segments longer than a blob segment allows
// are shortened deterministically while keeping their extension.
func NamedKey(owner kernel.OwnerID, dir, name string) string {
	prefix := OwnerPrefix(owner)
	leaf := blobSegment(SanitizeFilename(name))
	var parts []string
	for _, part := range strings.Split(CleanDir(dir), "/") {
		if part != "" {
			parts = append(parts, blobSegment(part))
		}
	}
	if len(parts) == 0 {
		return prefix + leaf
	}
	d := strings.Join(parts, "/")
	if len(prefix)+len(d)+1+len(leaf)+stepAsideRoom > maxBlobKeyLen {
		sum := sha256.Sum256([]byte(d))
		d = "d-" + hex.EncodeToString(sum[:8])
	}
	return prefix + d + "/" + leaf
}

func blobSegment(seg string) string {
	if len(seg) <= maxBlobSegmentLen {
		return seg
	}
	ext := path.Ext(seg)
	if len(ext) <= 1 || len(ext) > maxExtLen {
		ext = ""
	}
	sum := sha256.Sum256([]byte(seg))
	tag := hex.EncodeToString(sum[:8])
	keep := maxBlobSegmentLen - 1 - len(tag) - len(ext)
	for keep > 0 && !utf8.RuneStart(seg[keep]) {
		keep--
	}
	head := strings.TrimRight(seg[:keep], "_.")
	if head == "" {
		return tag + ext
	}
	return head + "-" + tag + ext
}

// NamedPath is NamedKey without the owner's prefix: the path of the
// owner's space the old system, which kept every upload in that one
// space, had the upload at.
func NamedPath(dir, name string) string {
	if d := CleanDir(dir); d != "" {
		return d + "/" + SanitizeFilename(name)
	}
	return SanitizeFilename(name)
}

// CleanDir is the old ctxutil.SanitizePath: every segment cleaned by
// CleanName, empty and dot segments dropped.
func CleanDir(dir string) string {
	var clean []string
	for _, part := range strings.Split(dir, "/") {
		if part = strings.TrimSpace(part); part == "" || part == "." || part == ".." {
			continue
		}
		if c := CleanName(part); c != "" {
			clean = append(clean, c)
		}
	}
	return strings.Join(clean, "/")
}

// OwnsKey reports whether key is a safe key under owner's prefix.
func OwnsKey(owner kernel.OwnerID, key string) bool {
	return SafeKey(key) && strings.HasPrefix(key, OwnerPrefix(owner))
}

// NewNamedAttachment is a pending attachment stored under NamedKey rather
// than under its ID. Its Name is the cleaned file name. Any named key under
// the immutable object namespace u/<owner>/o/ steps aside immediately so it
// can never occupy or reuse a 4-segment u/<owner>/o/<id> key.
func NewNamedAttachment(owner kernel.OwnerID, dir, name string, d Declared, now time.Time, lim Limits) (Object, error) {
	d.Name = SanitizeFilename(name)
	o, err := NewPending(owner, UseAttachment, d, Path{}, now, lim)
	if err != nil {
		return Object{}, err
	}
	o.key = NamedKey(owner, dir, name)
	if strings.HasPrefix(o.key, OwnerPrefix(owner)+"o/") {
		o.StepAside()
	}
	return o, nil
}

// NewUnmeasuredAttachment is a pending named attachment whose size and digest
// are measured when the client uploads the body directly to the blob store.
func NewUnmeasuredAttachment(owner kernel.OwnerID, dir, name, mediaType string, now time.Time, lim Limits) (Object, error) {
	target, err := ParsePath(NamedPath(dir, name))
	if err != nil {
		return Object{}, err
	}
	o := Object{owner: owner, id: NewObjectID(), use: UseAttachment, target: target,
		decl:  Declared{MediaType: mediaType, Name: SanitizeFilename(name)},
		state: Pending, expiresAt: now.Add(lim.PendingTTL()), key: NamedKey(owner, dir, name)}
	if strings.HasPrefix(o.key, OwnerPrefix(owner)+"o/") {
		o.StepAside()
	}
	return o, nil
}

// StepAside moves a named attachment to <dir>/<id>/<name>, for when its
// key already holds other bytes: blobs are never overwritten.
func (o *Object) StepAside() {
	o.key = path.Dir(o.key) + "/" + string(o.id) + "/" + path.Base(o.key)
}
