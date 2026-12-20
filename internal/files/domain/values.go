package domain

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Use is what an object is for, which fixes its lifecycle.
type Use string

const (
	// UseAttachment: chat attachments and message images; terminal once
	// committed and never reclaimed.
	UseAttachment Use = "attachment"
	// UseEntry: cloud-space files, protected prefixes included; bound to one
	// SpaceEntry and reclaimed once released.
	UseEntry Use = "entry"
)

// ContentHash is a SHA-256 digest. The zero value means "no hash".
type ContentHash [32]byte

// HashOf returns the digest of data.
func HashOf(data []byte) ContentHash { return sha256.Sum256(data) }

// ParseContentHash parses 64 hex digits.
func ParseContentHash(s string) (ContentHash, error) {
	var h ContentHash
	if len(s) != 2*len(h) {
		return ContentHash{}, fmt.Errorf("%w: hash of %d chars", ErrInvalidDeclaration, len(s))
	}
	if _, err := hex.Decode(h[:], []byte(s)); err != nil {
		return ContentHash{}, fmt.Errorf("%w: hash: %v", ErrInvalidDeclaration, err)
	}
	return h, nil
}

func (h ContentHash) String() string { return hex.EncodeToString(h[:]) }

// IsZero reports a missing hash.
func (h ContentHash) IsZero() bool { return h == ContentHash{} }

// MD5Sum is an MD5 digest of a whole file, the digest the old frontend's
// upload plan names files by. The zero value means "not known": an object
// written before it was kept, or uploaded with only its SHA-256.
type MD5Sum [16]byte

// MD5Of returns the digest of data.
func MD5Of(data []byte) MD5Sum { return md5.Sum(data) }

// ParseMD5 parses 32 hex digits; "" is the zero MD5Sum.
func ParseMD5(s string) (MD5Sum, error) {
	var m MD5Sum
	if s == "" {
		return m, nil
	}
	if len(s) != 2*len(m) {
		return MD5Sum{}, fmt.Errorf("%w: md5 of %d chars", ErrInvalidDeclaration, len(s))
	}
	if _, err := hex.Decode(m[:], []byte(s)); err != nil {
		return MD5Sum{}, fmt.Errorf("%w: md5: %v", ErrInvalidDeclaration, err)
	}
	return m, nil
}

// String is the hex digest, "" for the zero MD5Sum.
func (m MD5Sum) String() string {
	if m.IsZero() {
		return ""
	}
	return hex.EncodeToString(m[:])
}

// IsZero reports an unknown digest.
func (m MD5Sum) IsZero() bool { return m == MD5Sum{} }

// ObjectID names one object. It is random, never reused and unrelated to
// the content.
type ObjectID string

// NewObjectID mints a fresh random ID.
func NewObjectID() ObjectID { return ObjectID(rand.Text()) }

// NewSpaceID mints a random version-4 UUID identifying one deployment's
// cloud space for an owner.
func NewSpaceID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// ParseObjectID validates an ID taken from outside.
func ParseObjectID(s string) (ObjectID, error) { return kernel.ParseID[ObjectID](s) }

// ObjectKey is the blob key of an entry object. It holds no Path, so
// replacing an entry never moves a blob.
func ObjectKey(owner kernel.OwnerID, id ObjectID) string {
	return "u/" + string(owner) + "/o/" + string(id)
}

// FileID is the stable logical identifier of a cloud-space file across moves
// and renames. Every Copy mints a fresh FileID sharing the underlying ObjectID.
type FileID string

// NewFileID mints a fresh random logical file identifier.
func NewFileID() FileID { return FileID("f_" + strings.ToLower(rand.Text())) }

// IsFileID reports whether s has the syntax of a logical file ID.
func IsFileID(s string) bool {
	if !strings.HasPrefix(s, "f_") || len(s) < 8 || len(s) > 64 {
		return false
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

// EntryToken is the CAS token of a SpaceEntry: "<object_id>:<version>". The
// empty token expects the entry to be absent. Legacy bare "<object_id>" tokens
// are also accepted when comparing against an entry.
type EntryToken string

// FormatEntryToken encodes obj and version into a CAS token.
func FormatEntryToken(obj ObjectID, version int64) EntryToken {
	if obj == "" {
		return ""
	}
	if version <= 0 {
		version = 1
	}
	return EntryToken(string(obj) + ":" + strconv.FormatInt(version, 10))
}

// ParseEntryToken splits tok into its ObjectID and optional version.
func ParseEntryToken(tok EntryToken) (obj ObjectID, version int64, hasVersion bool) {
	if tok == "" {
		return "", 0, false
	}
	if id, vStr, ok := strings.Cut(string(tok), ":"); ok {
		if v, err := strconv.ParseInt(vStr, 10, 64); err == nil && v > 0 && id != "" {
			return ObjectID(id), v, true
		}
	}
	return ObjectID(tok), 0, false
}

// TokenMatches reports whether expected matches cur (nil means absent).
func TokenMatches(expected EntryToken, cur *SpaceEntry) bool {
	if cur == nil {
		return expected == ""
	}
	if expected == "" {
		return false
	}
	obj, ver, hasVer := ParseEntryToken(expected)
	if obj != cur.object {
		return false
	}
	if hasVer {
		return ver == cur.version
	}
	return true
}

// ConsumerID names a context granted a protected prefix.
type ConsumerID string

const (
	ConsumerMemory   ConsumerID = "memory"
	ConsumerAgent    ConsumerID = "agent"
	ConsumerIdentity ConsumerID = "identity"
)

// Actor is the caller. An empty Consumer is the user acting through the API.
type Actor struct {
	Owner    kernel.OwnerID
	Consumer ConsumerID
}

// Declared is what the uploader claims before the bytes arrive. Name is
// the sanitized file name of an upload, kept for downloads; it may be empty.
// MD5 is set only by a writer that holds the bytes.
type Declared struct {
	Size      int64
	Hash      ContentHash
	MediaType string
	Name      string
	MD5       MD5Sum
}

// Observed is what the blob store verified while writing.
type Observed struct {
	Size int64
	Hash ContentHash
}

// Limits are the per-form upload limits. Use NewLimits.
type Limits struct {
	maxSize    map[Use]int64
	pendingTTL time.Duration
}

// NewLimits checks that both uses have a positive MaxSize and that
// PendingTTL is positive.
func NewLimits(maxSize map[Use]int64, pendingTTL time.Duration) (Limits, error) {
	for _, u := range []Use{UseAttachment, UseEntry} {
		if maxSize[u] <= 0 {
			return Limits{}, fmt.Errorf("files: MaxSize[%s] = %d, want > 0", u, maxSize[u])
		}
	}
	if pendingTTL <= 0 {
		return Limits{}, fmt.Errorf("files: PendingTTL = %v, want > 0", pendingTTL)
	}
	return Limits{maxSize: map[Use]int64{UseAttachment: maxSize[UseAttachment], UseEntry: maxSize[UseEntry]},
		pendingTTL: pendingTTL}, nil
}

// MaxSize is the size limit of u.
func (l Limits) MaxSize(u Use) int64 { return l.maxSize[u] }

// PendingTTL is how long a pending object waits for its bytes.
func (l Limits) PendingTTL() time.Duration { return l.pendingTTL }
