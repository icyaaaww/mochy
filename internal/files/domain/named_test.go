package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Old TestUserScopedS3Key_* and file_handler.go:283: the key of an
// upload through the server is the owner prefix, the cleaned client
// directory and the cleaned file name, so the same name overwrites.
func TestNamedKey(t *testing.T) {
	for _, tt := range []struct{ owner, dir, name, want string }{
		{"user-abc", "", "report.pdf", "u/user-abc/report.pdf"},
		{"u1", "", "../../etc/passwd", "u/u1/passwd"},
		{"u1", "", "", "u/u1/file"},
		{"u1", "docs/reports", "a b.txt", "u/u1/docs/reports/a_b.txt"},
		{"u1", "/docs//./../x y/", "a.txt", "u/u1/docs/x_y/a.txt"},
		{"u1", `win\dir`, "a.txt", "u/u1/win_dir/a.txt"},
		{"u1", "图片/ok", "a.txt", "u/u1/ok/a.txt"},
		{"u1", " ", "a.txt", "u/u1/a.txt"},
	} {
		if got := NamedKey(kernel.OwnerID(tt.owner), tt.dir, tt.name); got != tt.want {
			t.Errorf("NamedKey(%q, %q, %q) = %q, want %q", tt.owner, tt.dir, tt.name, got, tt.want)
		}
	}
}

func TestCleanName(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"simple.txt", "simple.txt"},
		{"", ""},
		{"..", ""},
		{"_.x._", "x"},
	} {
		if got := CleanName(tt.in); got != tt.want {
			t.Errorf("CleanName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestNewNamedAttachment(t *testing.T) {
	now := time.Unix(1000, 0)
	d := Declared{Size: 1, Hash: HashOf([]byte("x")), MediaType: "text/plain"}
	o, err := NewNamedAttachment("u1", "docs", "a b.txt", d, now, testLimits(t))
	if err != nil {
		t.Fatal(err)
	}
	if o.Key() != "u/u1/docs/a_b.txt" || o.Declared().Name != "a_b.txt" || o.Use() != UseAttachment || o.State() != Pending {
		t.Fatalf("object key %q name %q use %s state %s", o.Key(), o.Declared().Name, o.Use(), o.State())
	}
	back := RestoreObject(o.Snapshot())
	if back.Key() != o.Key() {
		t.Fatalf("restored key %q, want %q", back.Key(), o.Key())
	}
	if _, err := NewNamedAttachment("u1", "", "x", Declared{Size: 1, MediaType: "text/plain"}, now, testLimits(t)); !errors.Is(err, ErrInvalidDeclaration) {
		t.Fatalf("no hash = %v, want ErrInvalidDeclaration", err)
	}
}

// A named key is the object's own: it is not parsed as an ID-keyed
// attachment, so it never resolves to another object.
func TestNamedKeyIsNotAnIDKey(t *testing.T) {
	if _, err := ParseAttachmentKey("u1", NamedKey("u1", "", "a.txt")); !errors.Is(err, ErrForbiddenKey) {
		t.Fatalf("ParseAttachmentKey(named) = %v, want ErrForbiddenKey", err)
	}
	if !OwnsKey("u1", "u/u1/docs/a.txt") || OwnsKey("u1", "u/u10/a.txt") || OwnsKey("u1", "u/u1/../x") {
		t.Fatal("OwnsKey must check the owner prefix and safety")
	}
}

// A name with ".." inside a segment is cleaned to itself, but SafeKey
// refuses any key containing "..", so the key the server gives such an
// upload is one its own key check does not accept. The old system had the
// same two rules. 钉待定行为：dotdot-in-name
func TestNamedKeyWithDotsInName(t *testing.T) {
	key := NamedKey("o1", "docs", "report..pdf")
	if key != "u/o1/docs/report..pdf" || SafeKey(key) || OwnsKey("o1", key) {
		t.Fatalf("key %q safe=%v owned=%v; want the cleaned name kept and the key refused", key, SafeKey(key), OwnsKey("o1", key))
	}
	if p, err := ParsePath(NamedPath("docs", "report..pdf")); err != nil || p.String() != "docs/report..pdf" {
		t.Fatalf("the space path of the same upload: %q, %v; want it accepted", p, err)
	}
}

// The blob store never overwrites, so a name taken by other bytes keeps
// the file name under a directory of the object's own ID.
func TestStepAside(t *testing.T) {
	o, err := NewNamedAttachment("u1", "docs", "a.png", decl("x"), t0, testLimits(t))
	if err != nil {
		t.Fatal(err)
	}
	o.StepAside()
	if want := "u/u1/docs/" + string(o.ID()) + "/a.png"; o.Key() != want {
		t.Fatalf("key %q, want %q", o.Key(), want)
	}
	r, err := NewNamedAttachment("u1", "", "a.png", decl("x"), t0, testLimits(t))
	if err != nil {
		t.Fatal(err)
	}
	r.StepAside()
	if want := "u/u1/" + string(r.ID()) + "/a.png"; r.Key() != want {
		t.Fatalf("root key %q, want %q", r.Key(), want)
	}
}

// NamedPath is NamedKey without the owner's prefix.
func TestNamedPath(t *testing.T) {
	for _, c := range []struct{ dir, name, want string }{
		{"", "pixel.png", "pixel.png"},
		{"images/uploaded", "a.png", "images/uploaded/a.png"},
		{"docs/a b/../", "my pic.png", "docs/a_b/my_pic.png"},
	} {
		if got := NamedPath(c.dir, c.name); got != c.want || NamedKey("u1", c.dir, c.name) != "u/u1/"+got {
			t.Errorf("NamedPath(%q, %q) = %q, want %q", c.dir, c.name, got, c.want)
		}
	}
}

func assertValidBlobKey(t *testing.T, key string) {
	t.Helper()
	if !SafeKey(key) || len(key) > maxBlobKeyLen {
		t.Fatalf("invalid key %q (len %d)", key, len(key))
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." || len(seg) > maxBlobSegmentLen {
			t.Fatalf("invalid segment %q (len %d) in %q", seg, len(seg), key)
		}
	}
}

func TestNamedKeyLongSegments(t *testing.T) {
	longA := strings.Repeat("a", 81) + ".txt"
	longB := strings.Repeat("a", 80) + "b.txt"
	kA := NamedKey("u1", "files", longA)
	kB := NamedKey("u1", "files", longB)
	assertValidBlobKey(t, kA)
	assertValidBlobKey(t, kB)
	if !strings.HasSuffix(kA, ".txt") || kA == kB {
		t.Fatalf("long keys kA=%q kB=%q, want distinct .txt keys", kA, kB)
	}
	if NamedKey("u1", "files", longA) != kA {
		t.Fatal("NamedKey must be deterministic")
	}

	// NewNamedAttachment keeps the full sanitized display name while its blob
	// key stays within segment and total-length limits even after StepAside.
	deepDir := strings.TrimSuffix(strings.Repeat(strings.Repeat("d", 75)+"/", 8), "/")
	o, err := NewNamedAttachment("u1", deepDir, longA, decl("x"), t0, testLimits(t))
	if err != nil {
		t.Fatal(err)
	}
	if o.Declared().Name != longA {
		t.Fatalf("declared name %q, want %q", o.Declared().Name, longA)
	}
	assertValidBlobKey(t, o.Key())
	o.StepAside()
	assertValidBlobKey(t, o.Key())
}

func TestUnmeasuredAttachmentLifecycle(t *testing.T) {
	lim := testLimits(t)
	if o, err := NewUnmeasuredAttachment("u1", "files", "a.txt", "", t0, lim); err != nil || o.Declared().MediaType != "" {
		t.Fatalf("unknown media type = %+v, %v", o.Declared(), err)
	}
	o, err := NewUnmeasuredAttachment("u1", "images/uploaded", "a b.png", "image/png", t0, lim)
	if err != nil {
		t.Fatal(err)
	}
	if o.Key() != "u/u1/images/uploaded/a_b.png" || o.Declared().Name != "a_b.png" || !o.Declared().Hash.IsZero() {
		t.Fatalf("unmeasured attachment = key %q decl %+v", o.Key(), o.Declared())
	}
	obs := Observed{Size: 3, Hash: HashOf([]byte("png"))}
	if err := o.Commit(obs, t0); !errors.Is(err, ErrContentMismatch) {
		t.Fatalf("unmeasured Commit = %v, want ErrContentMismatch", err)
	}
	if err := o.Measure(Observed{Size: lim.MaxSize(UseAttachment) + 1, Hash: obs.Hash}, MD5Of([]byte("png")), "image/png", lim, t0); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized Measure = %v, want ErrTooLarge", err)
	}
	if err := o.Measure(obs, MD5Of([]byte("png")), "image/png", lim, t0.Add(lim.PendingTTL())); !errors.Is(err, ErrObjectExpired) {
		t.Fatalf("expired Measure = %v, want ErrObjectExpired", err)
	}
	if err := o.Measure(obs, MD5Of([]byte("png")), "image/png", lim, t0); err != nil {
		t.Fatal(err)
	}
	if o.State() != Pending || o.Unmeasured() || !o.StagedUpload() || o.Declared().Size != 3 || o.Declared().Hash != obs.Hash {
		t.Fatalf("measured state %s unmeasured=%v staged=%v decl %+v", o.State(), o.Unmeasured(), o.StagedUpload(), o.Declared())
	}
	if err := o.Commit(Observed{Size: 3, Hash: HashOf([]byte("jpg"))}, t0); !errors.Is(err, ErrContentMismatch) {
		t.Fatalf("mismatched Commit after Measure = %v, want ErrContentMismatch", err)
	}
	if err := o.Commit(obs, t0); err != nil {
		t.Fatal(err)
	}
	if o.State() != Committed || o.Declared().Size != 3 || o.Declared().Hash != obs.Hash {
		t.Fatalf("committed state %s decl %+v", o.State(), o.Declared())
	}
}

func TestNamedAttachmentsNeverCollideWithImmutableObjectNamespace(t *testing.T) {
	lim := testLimits(t)
	owner := kernel.OwnerID("u1")
	reclaimedID := ObjectID("0123456789abcdef0123456789")
	immutableKey := ObjectKey(owner, reclaimedID)

	named, err := NewNamedAttachment(owner, "o", string(reclaimedID), decl("new"), t0, lim)
	if err != nil {
		t.Fatal(err)
	}
	wantNamed := "u/u1/o/" + string(named.ID()) + "/" + string(reclaimedID)
	if named.Key() != wantNamed {
		t.Fatalf("NewNamedAttachment in o/ = %q, want %q", named.Key(), wantNamed)
	}
	if named.Key() == immutableKey || IsImmutableObjectKey(owner, named.ID(), named.Key()) || IsImmutableObjectKey(owner, reclaimedID, named.Key()) {
		t.Fatalf("NewNamedAttachment collided with immutable namespace: %q", named.Key())
	}

	unmeasured, err := NewUnmeasuredAttachment(owner, "o", string(reclaimedID), "image/png", t0, lim)
	if err != nil {
		t.Fatal(err)
	}
	wantUnmeasured := "u/u1/o/" + string(unmeasured.ID()) + "/" + string(reclaimedID)
	if unmeasured.Key() != wantUnmeasured {
		t.Fatalf("NewUnmeasuredAttachment in o/ = %q, want %q", unmeasured.Key(), wantUnmeasured)
	}
	if unmeasured.Key() == immutableKey || IsImmutableObjectKey(owner, unmeasured.ID(), unmeasured.Key()) || IsImmutableObjectKey(owner, reclaimedID, unmeasured.Key()) {
		t.Fatalf("NewUnmeasuredAttachment collided with immutable namespace: %q", unmeasured.Key())
	}
}
