package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestSanitizeFilename(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"simple.txt", "simple.txt"},
		{"path/to/file.txt", "file.txt"},
		{"../../etc/passwd", "passwd"},
		{"hello world.png", "hello_world.png"},
		{"hello world.txt", "hello_world.txt"},
		{"file-name_v2.tar.gz", "file-name_v2.tar.gz"},
		{`C:\dir\x.txt`, "C__dir_x.txt"},
		{"..", "file"},
		{"", "file"},
		{"图片.png", "png"},
		{"_.hidden._", "hidden"},
	} {
		if got := SanitizeFilename(tt.in); got != tt.want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSafeKey(t *testing.T) {
	for _, tt := range []struct {
		key  string
		safe bool
	}{
		{"u/file.txt", true},
		{"u/user-1/output.csv", true},
		{"file.txt", true},
		{"../secret", false},
		{"/absolute/path", false},
		{"has/../traversal", false},
		{"a..b", false},
		{`u\x`, false},
		{"u/x\x00", false},
		{"u/x\ny", false},
		{"", false},
	} {
		if got := SafeKey(tt.key); got != tt.safe {
			t.Errorf("SafeKey(%q) = %v, want %v", tt.key, got, tt.safe)
		}
	}
}

func TestAttachmentKeyLayout(t *testing.T) {
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	lim, err := NewLimits(map[Use]int64{UseAttachment: 100, UseEntry: 100}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		media, prefix, suffix string
	}{
		{"image/png", "u/user-1/images/uploaded/", ".png"},
		{"image/jpeg", "u/user-1/images/uploaded/", ".jpg"},
		{"IMAGE/WEBP; q=1", "u/user-1/images/uploaded/", ".webp"},
		{"image/gif", "u/user-1/images/uploaded/", ".gif"},
		{"image/bmp", "u/user-1/files/", ""},
		{"text/plain", "u/user-1/files/", ""},
	} {
		d := Declared{Size: 1, Hash: HashOf([]byte("x")), MediaType: tt.media}
		o, err := NewPending("user-1", UseAttachment, d, Path{}, now, lim)
		if err != nil {
			t.Fatal(err)
		}
		if o.Key() != ObjectKey("user-1", o.ID()) {
			t.Errorf("%s: unified attachment key %q, want %q", tt.media, o.Key(), ObjectKey("user-1", o.ID()))
		}
		// Pre-convergence attachments restored with an empty blob_key keep the
		// legacy layout and round-trip through ParseAttachmentKey.
		legacy := RestoreObject(ObjectSnapshot{
			Owner: "user-1", ID: o.ID(), Use: UseAttachment, Declared: d, State: Committed, ExpiresAt: now,
		})
		k := legacy.Key()
		if k != tt.prefix+string(legacy.ID())+tt.suffix {
			t.Errorf("%s: legacy key %q, want %s<id>%s", tt.media, k, tt.prefix, tt.suffix)
		}
		id, err := ParseAttachmentKey("user-1", k)
		if err != nil || id != legacy.ID() {
			t.Errorf("%s: ParseAttachmentKey(%q) = %q, %v", tt.media, k, id, err)
		}
	}
	e, err := NewPending("user-1", UseEntry, Declared{Size: 1, Hash: HashOf([]byte("x")), MediaType: "image/png"},
		Path{s: "a.png"}, now, lim)
	if err != nil {
		t.Fatal(err)
	}
	if e.Key() != ObjectKey("user-1", e.ID()) {
		t.Errorf("entry key %q, want ObjectKey", e.Key())
	}
}

func TestParseAttachmentKeyRefusals(t *testing.T) {
	owner := kernel.OwnerID("user-1")
	for _, key := range []string{
		"u/user-1/file.txt",                // not an attachment layout
		"u/user-2/files/ABC",               // another owner
		"u/user-10/files/ABC",              // prefix without its slash
		"u/user-1/o/ABC",                   // entry blob
		"other/secret.txt",                 // single-tenant outside u/<owner>/
		"../../etc/passwd",                 // traversal
		"u/user-1/files/../files/ABC",      // traversal inside the prefix
		"u/user-1/images/uploaded/ABC",     // image without extension
		"u/user-1/images/uploaded/A.B.png", // id with a dot
		"u/user-1/files/A/B",               // extra segment
		"u/user-1/files/",                  // empty id
		"",
	} {
		_, err := ParseAttachmentKey(owner, key)
		if !errors.Is(err, ErrForbiddenKey) {
			t.Errorf("ParseAttachmentKey(%q) = %v, want ErrForbiddenKey", key, err)
		}
		if err != nil && strings.Contains(err.Error(), "owner") {
			t.Errorf("error %q tells the reason", err)
		}
	}
}

func TestIsImmutableObjectKey(t *testing.T) {
	owner := kernel.OwnerID("owner-1")
	id := ObjectID("0123456789abcdef0123456789")
	otherID := ObjectID("fedcba9876543210fedcba9876")

	cases := []struct {
		name  string
		owner kernel.OwnerID
		id    ObjectID
		key   string
		want  bool
	}{
		{"unified object key", owner, id, ObjectKey(owner, id), true},
		{"legacy png attachment key", owner, id, "u/owner-1/images/uploaded/" + string(id) + ".png", false},
		{"legacy jpeg attachment key", owner, id, "u/owner-1/images/uploaded/" + string(id) + ".jpg", false},
		{"legacy file attachment key", owner, id, "u/owner-1/files/" + string(id), false},
		{"named key in docs", owner, id, NamedKey(owner, "docs", "shot.png"), false},
		{"named key at root", owner, id, NamedKey(owner, "", "shot.png"), false},
		{"named key matching another object id in docs", owner, id, NamedKey(owner, "docs", string(otherID)), false},
		{"named key matching another object id in files", owner, id, NamedKey(owner, "files", string(otherID)), false},
		{"named key matching own id in docs", owner, id, NamedKey(owner, "docs", string(id)), false},
		{"wrong owner", owner, id, ObjectKey("owner-2", id), false},
		{"wrong object id", owner, id, ObjectKey(owner, otherID), false},
		{"empty owner", "", id, ObjectKey(owner, id), false},
		{"empty id", owner, "", ObjectKey(owner, id), false},
		{"empty key", owner, id, "", false},
		{"unsafe traversal key", owner, id, "u/owner-1/o/../o/" + string(id), false},
		{"unsafe control key", owner, id, ObjectKey(owner, id) + "\x00", false},
	}
	for _, tc := range cases {
		if got := IsImmutableObjectKey(tc.owner, tc.id, tc.key); got != tc.want {
			t.Errorf("%s: IsImmutableObjectKey(%q, %q, %q) = %v, want %v", tc.name, tc.owner, tc.id, tc.key, got, tc.want)
		}
	}
}
