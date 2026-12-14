package imports

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// invalidError is a message history cannot hold; its item fails as
// invalid_conversation.
type invalidError struct{ err error }

func (e invalidError) Error() string { return e.err.Error() }
func (e invalidError) Unwrap() error { return e.err }

func invalid(format string, args ...any) error {
	return invalidError{fmt.Errorf(format, args...)}
}

var roles = map[msg.RoleType]wire.Role{"user": wire.RoleUser, "assistant": wire.RoleAssistant, "tool": wire.RoleTool}

// content is c as conversation imports it: each message one node, converted
// with reg, with the old message columns as its Origin and its inline
// images stored by content in s, which keeps no bytes in history. A system
// message is skipped: the old import stored it, but every run built its
// system prompt from the configuration, so a stored one never reached a
// model. The extra keys and the name are not history.
func content(ctx context.Context, s kit.ImageStore, reg *wire.Registry, owner kernel.OwnerID, c conversation) (convdomain.ImportContent, error) {
	out := convdomain.ImportContent{Title: c.Title, SyntheticNodeIDs: true}
	if c.TargetSessionID != "" {
		b, err := kit.Session(c.TargetSessionID)
		if err != nil {
			return convdomain.ImportContent{}, convdomain.ErrBranchNotFound
		}
		out.Target = b
	}
	for i, m := range c.Messages {
		role, ok := roles[m.Role]
		if !ok {
			continue
		}
		em := &msg.Message{Role: m.Role, Content: m.Content, ToolCalls: m.ToolCalls, ToolCallID: m.ToolCallID,
			ToolName: m.ToolName, ReasoningContent: m.ReasoningContent}
		var err error
		if em.UserInputMultiContent, err = storeInputs(ctx, s, owner, m.UserInputMultiContent); err != nil {
			return convdomain.ImportContent{}, fmt.Errorf("messages[%d]: %w", i, err)
		}
		if em.AssistantGenMultiContent, err = storeOutputs(ctx, s, owner, m.AssistantGenMultiContent); err != nil {
			return convdomain.ImportContent{}, fmt.Errorf("messages[%d]: %w", i, err)
		}
		n, err := msg.ToWire(reg, msg.Node{ID: kernel.NodeID(fmt.Sprintf("m%d", i)),
			Meta: msg.NodeMeta{Kind: role, Origin: convdomain.ImportedOrigin(role, m.Model, m.AgentID)}, Msg: em})
		if err != nil {
			return convdomain.ImportContent{}, invalid("messages[%d]: %v", i, err)
		}
		raw, err := wire.Encode(n)
		if err != nil {
			return convdomain.ImportContent{}, err
		}
		var at time.Time
		if m.CreatedAt != nil {
			at = *m.CreatedAt
		}
		out.Raw, out.At = append(out.Raw, raw), append(out.At, at)
	}
	if len(out.Raw) == 0 {
		return convdomain.ImportContent{}, invalid("conversation has only system messages, which history does not keep")
	}
	return out, nil
}

// History names media only by the blob of bytes stored here, so a part
// carrying an internal blob key or naming its media only by URL fails its
// conversation: an external URL cannot be kept, and a client-supplied blob
// key could name another owner's file. An image's inline bytes win over a
// URL it also names.
func storeInputs(ctx context.Context, s kit.ImageStore, owner kernel.OwnerID, in []msg.MessageInputPart) ([]msg.MessageInputPart, error) {
	out := slices.Clone(in)
	for i, p := range out {
		if _, has := p.Extra[msg.BlobKeyExtra]; has {
			return nil, invalid("an imported part cannot reference a stored blob key")
		}
		out[i].Extra = nil
		if p.File != nil && p.File.URL != nil {
			return nil, invalid("a file named by URL is not kept in history")
		}
		if p.Image == nil {
			continue
		}
		if p.Image.Base64Data == nil {
			if p.Image.URL != nil {
				return nil, invalid("an image named by URL is not kept in history; send it as base64data")
			}
			continue
		}
		img := *p.Image
		key, mime, err := storeImage(ctx, s, owner, *img.Base64Data, img.MIMEType)
		if err != nil {
			return nil, err
		}
		img.Base64Data, img.URL, img.MIMEType = nil, nil, mime
		out[i].Image = &img
		msg.SetInputBlobKey(&out[i], key)
	}
	return out, nil
}

func storeOutputs(ctx context.Context, s kit.ImageStore, owner kernel.OwnerID, in []msg.MessageOutputPart) ([]msg.MessageOutputPart, error) {
	out := slices.Clone(in)
	for i, p := range out {
		if _, has := p.Extra[msg.BlobKeyExtra]; has {
			return nil, invalid("an imported part cannot reference a stored blob key")
		}
		out[i].Extra = nil
		if p.Image == nil {
			continue
		}
		if p.Image.Base64Data == nil {
			if p.Image.URL != nil {
				return nil, invalid("an image named by URL is not kept in history; send it as base64data")
			}
			continue
		}
		img := *p.Image
		key, mime, err := storeImage(ctx, s, owner, *img.Base64Data, img.MIMEType)
		if err != nil {
			return nil, err
		}
		img.Base64Data, img.URL, img.MIMEType = nil, nil, mime
		out[i].Image = &img
		msg.SetOutputBlobKey(&out[i], key)
	}
	return out, nil
}

// storeImage stores an inline image by content, with the MIME type it
// declares, and returns its bare blob key and that type. As the old upload
// did, the type is not checked; storage needs one, so an undeclared type
// is stored as octet-stream and history keeps it undeclared.
func storeImage(ctx context.Context, s kit.ImageStore, owner kernel.OwnerID, b64, mime string) (string, string, error) {
	data, err := rundomain.DecodeBase64(b64)
	if err != nil {
		return "", "", invalidError{err}
	}
	stored := mime
	if stored == "" {
		stored = "application/octet-stream"
	}
	key, err := s.PutImage(ctx, owner, stored, bytes.NewReader(data))
	if err != nil {
		return "", "", fmt.Errorf("compat: store imported image: %w", err)
	}
	return key, mime, nil
}
