package sessions

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
)

// signer signs a GET of the owner's attachment key (kit.Files), reusing a
// URL for most of its five minute life.
type signer interface {
	Sign(ctx context.Context, owner kernel.OwnerID, key string) (filesapp.Signed, error)
}

// inliner reads the bytes history shows inline (old ImageURLConverter
// with canSign false): nil bytes when the deployment's signed URLs are
// public or maxBytes is exceeded, and history then shows URLs only. Files
// implements it when it can; without it history shows URLs only.
type inliner interface {
	HistoryBytesBounded(ctx context.Context, owner kernel.OwnerID, key string, maxBytes int64) ([]byte, error)
}

// Image Extra keys naming the stored object, its logical ref, an
// inspection copy's origin ref, logical file ID, and deleted tombstone flag.
const (
	extraS3Key     = "s3_key"
	extraRef       = "ref"
	extraSourceRef = "source_ref"
	extraFileID    = "file_id"
	extraDeleted   = "deleted"
)

// signImages shows each stored image of m as the old history did, and a
// user message's text parts also as its content, as the old one kept both:
// {type: image_url, image: {url: a signed GET, extra: {s3_key, ref, ...}}},
// with base64data too when the deployment inlines. An image that cannot be
// signed or read keeps its metadata without a URL. Revoked attachments are
// rejected before signing or inlining and marked deleted: true.
func (c *converter) signImages(ctx context.Context, branch kernel.BranchID, node wire.Node, m *msg.Message) {
	if m.Role == "user" && m.Content == "" {
		m.Content = joinedText(m)
	}
	images := storedImages(node)
	files := storedFiles(node)
	if len(m.UserInputMultiContent) > 0 {
		kept := m.UserInputMultiContent[:0]
		for _, p := range m.UserInputMultiContent {
			if p.File != nil && msg.InputFileInternal(p) {
				continue
			}
			kept = append(kept, p)
		}
		m.UserInputMultiContent = kept
	}
	imgIdx, fileIdx := 0, 0
	for i := range m.UserInputMultiContent {
		p := &m.UserInputMultiContent[i]
		key, stored := msg.InputBlobKey(*p)
		msg.ClearInputBlobKey(p)
		if p.Image != nil {
			//lint:ignore SA1019 the old wire shape carries image metadata in image.extra
			c.sign(ctx, branch, node.ID, images, imgIdx, key, stored, &p.Image.URL, &p.Image.Extra, &p.Image.Base64Data)
			imgIdx++
		} else if p.File != nil {
			//lint:ignore SA1019 the old wire shape carries file metadata in file.extra
			c.signFile(ctx, branch, node.ID, files, fileIdx, key, stored, &p.File.URL, &p.File.Extra)
			fileIdx++
		}
	}
	for i := range m.AssistantGenMultiContent {
		p := &m.AssistantGenMultiContent[i]
		key, stored := msg.OutputBlobKey(*p)
		msg.ClearOutputBlobKey(p)
		if p.Image != nil {
			//lint:ignore SA1019 the old wire shape carries image metadata in image.extra
			c.sign(ctx, branch, node.ID, images, imgIdx, key, stored, &p.Image.URL, &p.Image.Extra, &p.Image.Base64Data)
			imgIdx++
		}
	}
}

// nodeImage is an Image part of a node with its place among the node's
// attachments.
type nodeImage struct {
	attach int
	img    wire.Image
}

// nodeFile is a File part of a node with its place among the node's attachments.
type nodeFile struct {
	attach int
	file   wire.File
}

// storedImages are n's Image parts in order.
func storedImages(n wire.Node) []nodeImage {
	var out []nodeImage
	attach := wire.AttachmentIndices(n.Parts)
	for i, p := range n.Parts {
		if img, ok := p.(wire.Image); ok {
			out = append(out, nodeImage{attach[i], img})
		}
	}
	return out
}

// storedFiles are n's File parts in order.
func storedFiles(n wire.Node) []nodeFile {
	var out []nodeFile
	attach := wire.AttachmentIndices(n.Parts)
	for i, p := range n.Parts {
		if f, ok := p.(wire.File); ok && !f.Internal {
			out = append(out, nodeFile{attach[i], f})
		}
	}
	return out
}

// sign merges s3_key, ref, and source_ref into Extra (preserving any existing
// keys) and shows a stored image (key, when stored) by its bytes when the
// deployment inlines, else by its signed GET; an image that cannot be read
// falls back to the GET. Revoked attachments are caught before inlining or
// signing and marked deleted: true.
func (c *converter) sign(ctx context.Context, branch kernel.BranchID, node kernel.NodeID, images []nodeImage, imgIdx int, key string, stored bool, url **string, extra *map[string]any, b64 **string) {
	var ref, source, refID, fileID string
	if imgIdx < len(images) && images[imgIdx].img.Key != "" {
		ref = resourceuri.FormatAttachment(node, images[imgIdx].attach)
		source = images[imgIdx].img.SourceRef.Format()
		if branch != "" && node != "" {
			refID = fmt.Sprintf("%s:%s:%d", branch, node, images[imgIdx].attach)
		}
		fileID = images[imgIdx].img.FileID
	}
	if ref != "" {
		if *extra == nil {
			*extra = map[string]any{}
		}
		(*extra)[extraRef] = ref
		if source != "" {
			(*extra)[extraSourceRef] = source
		}
		if fileID != "" {
			(*extra)[extraFileID] = fileID
		}
	}
	if !stored {
		return
	}
	*url = nil
	if *extra == nil {
		*extra = map[string]any{}
	}
	(*extra)[extraS3Key] = key
	if c.d.refs != nil {
		if err := c.d.refs.CheckRefLive(ctx, c.p.Owner, refID, filesdomain.FileID(fileID), key); errors.Is(err, filesdomain.ErrObjectDeleted) {
			*b64 = nil
			(*extra)[extraDeleted] = true
			return
		}
	}
	if data := c.inlined(ctx, key); data != nil {
		enc := base64.StdEncoding.EncodeToString(data)
		*b64 = &enc
		return
	}
	if s, err := c.d.files.Sign(ctx, c.p.Owner, key); err != nil {
		c.d.log.WarnContext(ctx, "compat/sessions: sign image", "key", key, "err", err)
	} else {
		*url = &s.URL
	}
}

func (c *converter) signFile(ctx context.Context, branch kernel.BranchID, node kernel.NodeID, files []nodeFile, fileIdx int, key string, stored bool, url **string, extra *map[string]any) {
	var ref, refID, fileID string
	if fileIdx < len(files) && files[fileIdx].file.Key != "" {
		ref = resourceuri.FormatAttachment(node, files[fileIdx].attach)
		if branch != "" && node != "" {
			refID = fmt.Sprintf("%s:%s:%d", branch, node, files[fileIdx].attach)
		}
		fileID = files[fileIdx].file.FileID
	}
	if ref != "" {
		if *extra == nil {
			*extra = map[string]any{}
		}
		(*extra)[extraRef] = ref
		if fileID != "" {
			(*extra)[extraFileID] = fileID
		}
	}
	if !stored {
		return
	}
	*url = nil
	if *extra == nil {
		*extra = map[string]any{}
	}
	(*extra)[extraS3Key] = key
	if c.d.refs != nil {
		if err := c.d.refs.CheckRefLive(ctx, c.p.Owner, refID, filesdomain.FileID(fileID), key); errors.Is(err, filesdomain.ErrObjectDeleted) {
			(*extra)[extraDeleted] = true
			return
		}
	}
	if s, err := c.d.files.Sign(ctx, c.p.Owner, key); err != nil {
		c.d.log.WarnContext(ctx, "compat/sessions: sign file", "key", key, "err", err)
	} else {
		*url = &s.URL
	}
}

// inlined is the image's bytes when the deployment inlines within the
// per-response byte budget, else nil.
func (c *converter) inlined(ctx context.Context, key string) []byte {
	if c.d.inline == nil || c.inlineRemaining <= 0 {
		return nil
	}
	data, err := c.d.inline.HistoryBytesBounded(ctx, c.p.Owner, key, c.inlineRemaining)
	if err != nil {
		c.d.log.WarnContext(ctx, "compat/sessions: inline image", "key", key, "err", err)
		return nil
	}
	if data != nil {
		c.inlineRemaining -= int64(len(data))
	}
	return data
}

// joinedText is the old content of a user message with parts: its text
// parts concatenated (old parseRunAgentContent).
func joinedText(m *msg.Message) string {
	var b strings.Builder
	for _, p := range m.UserInputMultiContent {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}
