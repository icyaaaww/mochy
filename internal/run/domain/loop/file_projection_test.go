package loop

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestProjectContextDeletedAndArbitraryFiles(t *testing.T) {
	t.Parallel()
	nodes := []wire.Node{
		{ID: "u1", Role: wire.RoleUser, Origin: wire.Origin{Run: "r1"}, Parts: wire.Parts{
			wire.Text{Text: "check these"},
			wire.Image{Key: "u/o1/o/obj1", FileID: "f_A", Mime: "image/png"},
			wire.Image{Key: "u/o1/o/obj1", FileID: "f_B", Mime: "image/png"},
			wire.File{Key: "u/o1/o/obj2", FileID: "f_csv", Name: "sales.csv", Mime: "text/csv", Size: 2048},
			wire.File{Key: "u/o1/o/obj3", FileID: "f_pdf", Name: "spec.pdf", Mime: "application/pdf", Size: 4096},
			wire.File{Key: "u/o1/o/obj4", FileID: "f_del", Name: "secret.docx", Mime: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Size: 512},
		}},
	}
	res := ProjectContextImages(ImageProjectionInput{
		Mode:         ProjectAgentLazyRead,
		CurrentRun:   "r1",
		HasCloudPull: true,
		Entries:      timeline(nodes...),
		Body:         shownOf(nodes),
		DeletedAttachments: map[string]bool{
			"attachment:/u1/0": true, // image f_A deleted; sibling f_B shares blob key u/o1/o/obj1 and stays live!
			"f_del":            true, // secret.docx deleted
		},
	})
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if !res.Entries[0].Modified {
		t.Fatal("expected modified entry")
	}
	parts := res.Entries[0].Node.Parts
	var texts []string
	var keptImages []wire.Image
	var keptFiles []wire.File
	for _, p := range parts {
		switch v := p.(type) {
		case wire.Text:
			texts = append(texts, v.Text)
		case wire.Image:
			keptImages = append(keptImages, v)
		case wire.File:
			keptFiles = append(keptFiles, v)
		}
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, "[attachment deleted by user: image]") {
		t.Fatalf("missing deleted image tombstone in %q", joined)
	}
	if !strings.Contains(joined, "[attachment deleted by user: secret.docx]") {
		t.Fatalf("missing deleted file tombstone in %q", joined)
	}
	if !strings.Contains(joined, "[Attached file: sales.csv (2.0 KB, text/csv), ref: attachment:/u1/2; use Read(\"attachment:/u1/2\") or Grep(path=\"attachment:/u1/2\")") {
		t.Fatalf("missing degraded CSV file note with Read/Grep/Copy hint in %q", joined)
	}
	if len(keptImages) != 1 || keptImages[0].FileID != "f_B" {
		t.Fatalf("keptImages = %+v, want only sibling f_B", keptImages)
	}
	if len(keptFiles) != 1 || keptFiles[0].Name != "spec.pdf" {
		t.Fatalf("keptFiles = %+v, want only native spec.pdf", keptFiles)
	}
}
