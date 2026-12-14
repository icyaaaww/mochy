package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// importInvalidError marks a message that history cannot represent; its item
// fails as invalid_conversation without aborting other batch items.
type importInvalidError struct{ err error }

func (e importInvalidError) Error() string { return e.err.Error() }
func (e importInvalidError) Unwrap() error { return e.err }

func importInvalid(format string, args ...any) error {
	return importInvalidError{fmt.Errorf(format, args...)}
}

var importRoles = map[msg.RoleType]wire.Role{
	"user":      wire.RoleUser,
	"assistant": wire.RoleAssistant,
	"tool":      wire.RoleTool,
}

// buildImportContent converts one validated conversation item into stored wire
// entries, skipping system messages and persisting inline base64 images as
// content-addressed blobs under owner.
func (h *handler) buildImportContent(ctx context.Context, owner kernel.OwnerID, c importConversation) (domain.ImportContent, error) {
	out := domain.ImportContent{Title: c.Title, SyntheticNodeIDs: true}
	if c.TargetSessionID != "" {
		b, err := kernel.ParseID[kernel.BranchID](c.TargetSessionID)
		if err != nil {
			return domain.ImportContent{}, domain.ErrBranchNotFound
		}
		out.Target = b
	}
	for i, m := range c.Messages {
		role, ok := importRoles[m.Role]
		if !ok {
			continue
		}
		em := &msg.Message{
			Role:             m.Role,
			Content:          m.Content,
			ToolCalls:        m.ToolCalls,
			ToolCallID:       m.ToolCallID,
			ToolName:         m.ToolName,
			ReasoningContent: m.ReasoningContent,
		}
		var err error
		if em.UserInputMultiContent, err = h.storeImportInputs(ctx, owner, m.UserInputMultiContent); err != nil {
			return domain.ImportContent{}, fmt.Errorf("messages[%d]: %w", i, err)
		}
		if em.AssistantGenMultiContent, err = h.storeImportOutputs(ctx, owner, m.AssistantGenMultiContent); err != nil {
			return domain.ImportContent{}, fmt.Errorf("messages[%d]: %w", i, err)
		}
		n, err := msg.ToWire(h.registry, msg.Node{
			ID: kernel.NodeID(fmt.Sprintf("m%d", i)),
			Meta: msg.NodeMeta{
				Kind:   role,
				Origin: domain.ImportedOrigin(role, m.Model, m.AgentID),
			},
			Msg: em,
		})
		if err != nil {
			return domain.ImportContent{}, importInvalid("messages[%d]: %v", i, err)
		}
		raw, err := wire.Encode(n)
		if err != nil {
			return domain.ImportContent{}, err
		}
		var at time.Time
		if m.CreatedAt != nil {
			at = *m.CreatedAt
		}
		out.Raw = append(out.Raw, raw)
		out.At = append(out.At, at)
	}
	if len(out.Raw) == 0 {
		return domain.ImportContent{}, importInvalid("conversation has only system messages, which history does not keep")
	}
	return out, nil
}

// storeImportInputs rejects client-supplied internal blob keys and media
// named only by URL (history stores blob keys owned by the caller only) and
// persists inline base64 images via files.Keys; an image's inline bytes win
// over a URL it also names.
func (h *handler) storeImportInputs(ctx context.Context, owner kernel.OwnerID, in []msg.MessageInputPart) ([]msg.MessageInputPart, error) {
	out := slices.Clone(in)
	for i, p := range out {
		if _, has := p.Extra[msg.BlobKeyExtra]; has {
			return nil, importInvalid("an imported part cannot reference a stored blob key")
		}
		out[i].Extra = nil
		if p.File != nil && p.File.URL != nil {
			return nil, importInvalid("a file named by URL is not kept in history")
		}
		if p.Image == nil {
			continue
		}
		if p.Image.Base64Data == nil {
			if p.Image.URL != nil {
				return nil, importInvalid("an image named by URL is not kept in history; send it as base64data")
			}
			continue
		}
		img := *p.Image
		key, mime, err := h.storeImportImage(ctx, owner, *img.Base64Data, img.MIMEType)
		if err != nil {
			return nil, err
		}
		img.Base64Data, img.URL, img.MIMEType = nil, nil, mime
		out[i].Image = &img
		msg.SetInputBlobKey(&out[i], key)
	}
	return out, nil
}

func (h *handler) storeImportOutputs(ctx context.Context, owner kernel.OwnerID, in []msg.MessageOutputPart) ([]msg.MessageOutputPart, error) {
	out := slices.Clone(in)
	for i, p := range out {
		if _, has := p.Extra[msg.BlobKeyExtra]; has {
			return nil, importInvalid("an imported part cannot reference a stored blob key")
		}
		out[i].Extra = nil
		if p.Image == nil {
			continue
		}
		if p.Image.Base64Data == nil {
			if p.Image.URL != nil {
				return nil, importInvalid("an image named by URL is not kept in history; send it as base64data")
			}
			continue
		}
		img := *p.Image
		key, mime, err := h.storeImportImage(ctx, owner, *img.Base64Data, img.MIMEType)
		if err != nil {
			return nil, err
		}
		img.Base64Data, img.URL, img.MIMEType = nil, nil, mime
		out[i].Image = &img
		msg.SetOutputBlobKey(&out[i], key)
	}
	return out, nil
}

// storeImportImage decodes inline base64 bytes with kernel.DecodeBase64,
// persists them under owner via files.Keys.PutImage (defaulting an undeclared
// MIME type to application/octet-stream in storage while preserving the
// declared value in history), and returns the bare blob key.
func (h *handler) storeImportImage(ctx context.Context, owner kernel.OwnerID, b64, mime string) (string, string, error) {
	data, err := kernel.DecodeBase64(b64)
	if err != nil {
		return "", "", importInvalidError{err}
	}
	if h.files == nil {
		return "", "", errors.New("conversation/httpapi: image store unavailable")
	}
	stored := mime
	if stored == "" {
		stored = "application/octet-stream"
	}
	key, err := h.files.PutImage(ctx, owner, stored, bytes.NewReader(data))
	if err != nil {
		return "", "", fmt.Errorf("conversation/httpapi: store imported image: %w", err)
	}
	return key, mime, nil
}
