package data_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
)

// testResolveAttachments resolves attachment references through the
// store: an image after a file is numbered after it, a fork reaches its
// parent's nodes up to the fork and its own, never the parent's later ones,
// a fork not yet made sees the parent cut at its site, and a batch leaves
// out what does not resolve while naming a copy by its original.
func testResolveAttachments(t *testing.T, f *fixture) {
	ctx := context.Background()
	root, child := f.branch("r"), f.branch("c")
	u1, a1, t1, a2 := f.node("u1"), f.node("a1"), f.node("t1"), f.node("a2")
	f.openRoot(t, f.tree("t"), root)
	lr := f.acquire(t, root)
	if _, err := f.append(root, 1, &lr,
		wire.Node{ID: u1, Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "look"},
			wire.File{Key: "k/doc", Name: "a.pdf", Mime: "application/pdf"},
			wire.Image{Key: "k/u", Mime: "image/png"}}},
		wire.Node{ID: a1, Role: wire.RoleAssistant, Parts: wire.Parts{wire.Image{Key: "k/a", Mime: "image/webp"}}},
		wire.Node{ID: t1, Role: wire.RoleUser, Parts: wire.Parts{
			wire.Image{Key: "k/copy", Mime: "image/jpeg", SourceRef: resourceuri.AttachmentRef{Node: a1, Index: 0}}}},
	); err != nil {
		t.Fatal(err)
	}
	f.fork(t, root, u1, child)
	lc := f.acquire(t, child)
	if _, err := f.append(child, 1, &lc, wire.Node{ID: a2, Role: wire.RoleAssistant,
		Parts: wire.Parts{wire.Image{Key: "k/a2", Mime: "image/png"}}}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		branch string
		ref    resourceuri.AttachmentRef
		want   string
	}{
		{"r", resourceuri.AttachmentRef{Node: u1, Index: 1}, "k/u"},
		{"r", resourceuri.AttachmentRef{Node: u1, Index: 0}, ""}, // the file
		{"r", resourceuri.AttachmentRef{Node: a2, Index: 0}, ""}, // the fork's
		{"c", resourceuri.AttachmentRef{Node: u1, Index: 1}, "k/u"},
		{"c", resourceuri.AttachmentRef{Node: a2, Index: 0}, "k/a2"},
		{"c", resourceuri.AttachmentRef{Node: a1, Index: 0}, ""}, // past the fork
	} {
		img, err := f.conv.ResolveAttachment(ctx, "owner", f.branch(c.branch), c.ref.Node, c.ref.Index)
		if c.want == "" && !errors.Is(err, app.ErrImageNotFound) || c.want != "" && (err != nil || img.Key != c.want) {
			t.Errorf("%s %+v = %+v, %v; want %q", c.branch, c.ref, img, err, c.want)
		}
	}
	if _, err := f.conv.ResolveAttachment(ctx, "stranger", root, u1, 1); err == nil {
		t.Error("another owner resolved the branch's attachment")
	}

	quote := func(at kernel.NodeID, ref resourceuri.AttachmentRef) ([]app.Quote, error) {
		var out []app.Quote
		err := f.conv.View(ctx, func(ctx context.Context, r app.Reads) error {
			var err error
			out, err = app.ResolveQuotes(ctx, r, "owner", root, at, []resourceuri.AttachmentRef{ref})
			return err
		})
		return out, err
	}
	if q, err := quote(t1, resourceuri.AttachmentRef{Node: t1, Index: 0}); err != nil || len(q) != 1 || q[0].Image.Key != "k/a" {
		t.Errorf("a copy at the fork node = %+v, %v; want its original", q, err)
	}
	if _, err := quote(u1, resourceuri.AttachmentRef{Node: a1, Index: 0}); !errors.Is(err, app.ErrImageNotFound) {
		t.Errorf("past the fork site = %v", err)
	}

	got, err := f.conv.ResolveAttachments(ctx, "owner", root, []resourceuri.AttachmentRef{
		{Node: t1, Index: 0}, {Node: a2, Index: 0}, {Node: u1, Index: 1}})
	if err != nil || len(got) != 2 || got[0].OriginKey != "key:k/a" || got[1].Image.Key != "k/u" || got[1].OriginKey != "key:k/u" {
		t.Errorf("ResolveAttachments = %+v, %v", got, err)
	}
}
