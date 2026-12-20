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
