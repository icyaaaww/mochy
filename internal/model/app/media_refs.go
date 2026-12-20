package app

import (
	"context"
	"fmt"
	"maps"

	"github.com/cloudwego/eino/schema"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
)

// checkAttachmentLive verifies that an attachment reference/file is not revoked
// and its backing object is live BEFORE consulting any per-call or in-process
// media cache.
func (c *call) checkAttachmentLive(ctx context.Context, fileID, key string) error {
	if c.r.images == nil {
		return nil
	}
	rp, ok := c.r.images.(interface{ Refs() *filesapp.RefService })
	if !ok {
		return nil
	}
	refs := rp.Refs()
	if refs == nil {
		return nil
	}
	return refs.CheckRefLive(ctx, c.spec.Owner, "", filesdomain.FileID(fileID), key)
}

func (u *userMedia) linkScoped(ctx context.Context, key string, fileID string, fitImage bool) (string, bool, error) {
	if fileID == "" {
		return "", false, nil
	}
	scoped, ok := u.c.r.images.(interface {
		ModelReadURL(ctx context.Context, owner kernel.OwnerID, key string, fileID filesdomain.FileID, fitImage bool) (string, error)
	})
	if !ok {
		return "", false, nil
	}
	url, err := scoped.ModelReadURL(ctx, u.c.spec.Owner, key, filesdomain.FileID(fileID), fitImage)
	return url, true, err
}

func deletedAttachmentNote(name string) string {
	if name == "" {
		name = "attachment"
	}
	return fmt.Sprintf("[attachment deleted by user: %s]", name)
}

func degradedFileNote(name string, size int64, mimeType, pullHint string) string {
	if name == "" {
		name = "file"
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	meta := mimeType
	if size > 0 {
		meta = fmt.Sprintf("%s, %s", formatFileSize(size), mimeType)
	}
	if pullHint != "" {
		return fmt.Sprintf("[Attached file: %s (%s); %s]", name, meta, pullHint)
	}
	return fmt.Sprintf("[Attached file: %s (%s)]", name, meta)
}

func formatFileSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func clearInputFileMeta(p *schema.MessageInputPart) {
	if p.Extra == nil {
		return
	}
	_, hasID := p.Extra[msg.FileIDExtra]
	_, hasSize := p.Extra[msg.FileSizeExtra]
	if !hasID && !hasSize {
		return
	}
	out := maps.Clone(p.Extra)
	delete(out, msg.FileIDExtra)
	delete(out, msg.FileSizeExtra)
	if len(out) == 0 {
		out = nil
	}
	p.Extra = out
}

func clearOutputFileMeta(p *schema.MessageOutputPart) {
	if p.Extra == nil {
		return
	}
	_, hasID := p.Extra[msg.FileIDExtra]
	_, hasSize := p.Extra[msg.FileSizeExtra]
	if !hasID && !hasSize {
		return
	}
	out := maps.Clone(p.Extra)
	delete(out, msg.FileIDExtra)
	delete(out, msg.FileSizeExtra)
	if len(out) == 0 {
		out = nil
	}
	p.Extra = out
}
