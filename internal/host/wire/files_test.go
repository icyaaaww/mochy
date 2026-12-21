package wire

import (
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	hostapp "github.com/mochyai/mochy/internal/host/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// filesOn is the stack's files on db, its work kinds registered.
func filesOn(t *testing.T, db store.DB) *filesStack {
	t.Helper()
	plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "")
	s, err := buildStack(t.Context(), db, testKeys(t), plan, catalogWith(nil), Options{}, "", nil, nil)
	if err != nil {
		t.Fatalf("buildStack: %v", err)
	}
	if err := RegisterKinds(s.Kinds, s.Jobs, nil); err != nil {
		t.Fatal(err)
	}
	return s.Files
}

func write(t *testing.T, x *filesStack, owner kernel.OwnerID, path, data string) {
	t.Helper()
	p, err := filesdomain.ParsePath(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = filesapp.NewWriteEntry(x.DB, x.Bind, x.Blob.Store, x.Clock, x.Config).Do(t.Context(),
		filesapp.WriteRequest{Actor: filesdomain.Actor{Owner: owner}, Path: p, Data: []byte(data), MediaType: "text/markdown"})
	if err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// User skills are u/<owner>/.agents/skills/<dir>/SKILL.md (old
// UserSkillsPrefix, DiscoverSkillsFromBlob): one per directory, named as
// its SKILL.md declares (the directory when it declares none), with the
// files under scripts/, references/ and assets/ as resources; a deeper
// SKILL.md, another owner's skill and a directory without one are not
// skills, and of two declaring one name the later directory is kept.
func TestUserSkills(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		x := filesOn(t, db)
		write(t, x, "o1", ".agents/skills/pdf/SKILL.md", "---\nname: pdf\n---\nbody")
		write(t, x, "o1", ".agents/skills/pdf/scripts/run.sh", "echo")
		write(t, x, "o1", ".agents/skills/pdf/notes.txt", "x")
		write(t, x, "o1", ".agents/skills/empty/scripts/a.sh", "x")
		write(t, x, "o1", ".agents/skills/deep/x/SKILL.md", "x")
		write(t, x, "o1", ".agents/skills/docs/SKILL.md", "---\nname: Docs Helper\n---\nfirst")
		write(t, x, "o1", ".agents/skills/docs2/SKILL.md", "---\nname: Docs Helper\n---\nsecond")
		write(t, x, "o1", ".agents/skills/plain/SKILL.md", "no front matter")
		write(t, x, "o2", ".agents/skills/other/SKILL.md", "x")
		fs, err := x.userSkills().List(t.Context(), "o1")
		if err != nil {
			t.Fatal(err)
		}
		byName := map[agentdomain.SkillName]agentapp.SkillFile{}
		for _, f := range fs {
			byName[f.Name] = f
		}
		pdf := byName["pdf"]
		if len(fs) != 3 || string(pdf.Content) != "---\nname: pdf\n---\nbody" ||
			pdf.BasePath != "space:/.agents/skills/pdf" || !slices.Equal(pdf.Resources, []string{"scripts/run.sh"}) {
			t.Fatalf("List = %+v", fs)
		}
		if d := byName["Docs Helper"]; !strings.HasSuffix(string(d.Content), "second") || d.BasePath != "space:/.agents/skills/docs2" {
			t.Fatalf("declared name = %+v", d)
		}
		if p, ok := byName["plain"]; !ok || string(p.Content) != "no front matter" {
			t.Fatalf("undeclared name = %+v", fs)
		}
	})
}

// files' Keys as model, tools and the loop use them: the same bytes or
// idemKey are one key; Read inlines a stored image and refuses another
// owner's key as ErrForbiddenKey; the space reads a path, never a key.
func TestFilePorts(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		ctx := t.Context()
		fs := filesOn(t, db)
		x := fs.Keys
		png := []byte("\x89PNG\r\n\x1a\nfake")
		k1, err := x.PutImage(ctx, "o1", "image/png", strings.NewReader(string(png)))
		if err != nil {
			t.Fatal(err)
		}
		if k2, err := x.PutImage(ctx, "o1", "image/png", strings.NewReader(string(png))); err != nil || k2 != k1 {
			t.Fatalf("PutImage again = %q, %v; want %q", k2, err, k1)
		}
		if !strings.HasPrefix(k1, "u/o1/o/") {
			t.Fatalf("image key %q", k1)
		}
		a1, err := x.Put(ctx, "o1", "run/0", "image/webp", strings.NewReader("w"))
		if err != nil {
			t.Fatal(err)
		}
		if a2, err := x.Put(ctx, "o1", "run/0", "image/webp", strings.NewReader("w")); err != nil || a2 != a1 {
			t.Fatalf("Put again = %q, %v; want %q", a2, err, a1)
		}

		data, mime, err := x.Read(ctx, "o1", k1)
		if err != nil || string(data) != string(png) || mime != "image/png" {
			t.Fatalf("Images.Read = %q %q %v", data, mime, err)
		}
		if b, err := x.HistoryBytesBounded(ctx, "o1", k1, filesapp.HistoryInlineBudget); err != nil || string(b) != string(png) {
			t.Fatalf("HistoryBytesBounded on a private store = %q, %v", b, err)
		}
		if _, err := x.HistoryBytesBounded(ctx, "o2", k1, filesapp.HistoryInlineBudget); !errors.Is(err, filesdomain.ErrForbiddenKey) {
			t.Fatalf("another owner's HistoryBytesBounded = %v, want ErrForbiddenKey", err)
		}
		if _, _, err := x.Read(ctx, "o2", k1); !errors.Is(err, filesdomain.ErrForbiddenKey) {
			t.Fatalf("another owner's Read = %v, want ErrForbiddenKey", err)
		}
		if _, err := x.ModelURL(ctx, "o2", k1); !errors.Is(err, filesdomain.ErrForbiddenKey) {
			t.Fatalf("another owner's ModelURL = %v, want ErrForbiddenKey", err)
		}
		if ok, err := x.Allowed(ctx, "o2", k1); err != nil || ok {
			t.Fatalf("Allowed(o2) = %v, %v", ok, err)
		}

		// Read's space port takes a space path only: an attachment key names
		// no space entry, and another owner's path is not found.
		write(t, fs, "o1", "docs/a.md", "# a")
		for _, c := range []struct {
			owner kernel.OwnerID
			path  string
			want  string
		}{{"o1", "docs/a.md", "# a"}, {"o1", k1, ""}, {"o2", "docs/a.md", ""}} {
			p, err := filesdomain.ParsePath(c.path)
			if err != nil {
				t.Fatal(err)
			}
			v, rc, err := fs.Space.Read(ctx, c.owner, p, 0, filesapp.WholeFile)
			if c.want == "" {
				if !errors.Is(err, filesdomain.ErrNotFound) {
					t.Errorf("Space.Read(%s, %s) = %v, want ErrNotFound", c.owner, c.path, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("Space.Read(%s): %v", c.path, err)
			}
			b, _ := io.ReadAll(rc)
			rc.Close()
			if string(b) != c.want || v.MediaType != "text/markdown" {
				t.Errorf("Space.Read(%s) = %q %+v", c.path, b, v)
			}
		}
	})
}

// TestFilesLimitApplied: the plan's file limit reaches files.
func TestFilesLimitApplied(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		plan, err := hostdomain.Plan(hostdomain.BinaryServer, hostdomain.RawConfig{Form: hostdomain.FormSingle,
			DSN: "sqlite:unused", BlobDir: t.TempDir(), Listen: "127.0.0.1:0", RootKey: kernel.NewSecret("r"),
			Timings: hostdomain.DefaultTimings(), MaxFileSize: 4})
		if err != nil {
			t.Fatal(err)
		}
		s, err := buildStack(t.Context(), db, testKeys(t), plan, catalogWith(nil), Options{}, "", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := filesdomain.ParsePath("big.md")
		_, err = filesapp.NewWriteEntry(s.Files.DB, s.Files.Bind, s.Files.Blob.Store, s.Files.Clock, s.Files.Config).Do(t.Context(),
			filesapp.WriteRequest{Actor: filesdomain.Actor{Owner: "u1"}, Path: p, Data: []byte("12345"), MediaType: "text/markdown"})
		if !errors.Is(err, filesdomain.ErrTooLarge) {
			t.Fatalf("write of 5 bytes under a 4-byte limit = %v, want ErrTooLarge", err)
		}
	})
}

func TestFilesModelEdgeWiringAndValidation(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		edgeOpt := Options{
			ModelEdge: filesapp.ModelEdgeConfig{
				Mode:   filesapp.ModelEdgeHMAC,
				Origin: "https://oss.example.com",
				KeyID:  "k1",
				Secret: kernel.NewSecret(strings.Repeat("e", 32)),
			},
		}

		// LocalFS plan must reject ModelEdgeMode != "".
		localPlan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "")
		if _, err := buildStack(t.Context(), db, testKeys(t), localPlan, catalogWith(nil), edgeOpt, "", nil, nil); !errors.Is(err, hostdomain.ErrInvalidConfig) {
			t.Fatalf("localfs with model edge = %v, want ErrInvalidConfig", err)
		}

		// S3 plan auto-fills Bucket and KeyPrefix from BlobProvider.
		s3Plan, err := hostdomain.Plan(hostdomain.BinaryServer, hostdomain.RawConfig{
			Form:    hostdomain.FormSingle,
			DSN:     "sqlite:unused",
			BlobDir: t.TempDir(),
			BlobURL: "s3://wired-bucket?prefix=tenant/prod/",
			Listen:  "127.0.0.1:0",
			RootKey: kernel.NewSecret("r"),
			Timings: hostdomain.DefaultTimings(),
		})
		if err != nil {
			t.Fatal(err)
		}
		cat := catalogWith(nil)
		cat.Blob = maps.Clone(cat.Blob)
		openLocal := cat.Blob[hostdomain.BlobLocalFS]
		cat.Blob[hostdomain.BlobS3] = func(cfg hostdomain.RawConfig) (hostapp.BlobProvider, error) {
			bp, err := openLocal(cfg)
			if err != nil {
				return hostapp.BlobProvider{}, err
			}
			bp.Bucket = "wired-bucket"
			bp.KeyPrefix = "tenant/prod/"
			return bp, nil
		}
		s, err := buildStack(t.Context(), db, testKeys(t), s3Plan, cat, edgeOpt, "", nil, nil)
		if err != nil {
			t.Fatalf("s3 buildStack with model edge: %v", err)
		}
		if err := RegisterKinds(s.Kinds, s.Jobs, nil); err != nil {
			t.Fatal(err)
		}
		if !s.Files.Keys.EdgeModelURLsEnabled() || s.Files.Keys.AppModelURLsEnabled() {
			t.Fatalf("edge=%v app=%v, want edge=true app=false", s.Files.Keys.EdgeModelURLsEnabled(), s.Files.Keys.AppModelURLsEnabled())
		}
		key, err := s.Files.Keys.PutImage(t.Context(), "o1", "image/png", strings.NewReader("png-bytes"))
		if err != nil {
			t.Fatal(err)
		}
		u, err := s.Files.Keys.ModelReadURL(t.Context(), "o1", key, "", false)
		if err != nil || !strings.HasPrefix(u, "https://oss.example.com/model?token=") {
			t.Fatalf("ModelReadURL = %q, %v", u, err)
		}
	})
}
