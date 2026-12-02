package sessions

import (
	"context"
	"encoding/base64"
	"strings"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
)

// signer signs a GET of the owner's attachment key (kit.Files), reusing a
// URL for most of its five minute life.
type signer interface {
	Sign(ctx context.Context, owner kernel.OwnerID, key string) (filesapp.Signed, error)
}

// inliner reads the bytes history shows inline (old ImageURLConverter
// with canSign false): nil bytes when the deployment's signed URLs are
// public, and history then shows URLs only. Files implements it when it
// can; without it history shows URLs only.
type inliner interface {
	HistoryBytes(ctx context.Context, owner kernel.OwnerID, key string) ([]byte, error)
}

// extraS3Key is the old image Extra key naming the stored object.
const extraS3Key = "s3_key"

// signImages shows each stored image of m as the old history did, and a
// user message's text parts also as its content, as the old one kept both:
// {type: image_url, image: {url: a signed GET, extra: {s3_key}}} (fe
// sessionInbox.test.ts:186, old ImageURLConverter.SignForDisplay), with
// base64data too when the deployment inlines (s15 golden). An image that
// cannot be signed or read keeps its s3_key without that field.
func (c *converter) signImages(ctx context.Context, m *msg.Message) {
	if m.Role == "user" && m.Content == "" {
		m.Content = joinedText(m)
	}
	for i := range m.UserInputMultiContent {
		p := &m.UserInputMultiContent[i]
		key, ok := msg.InputBlobKey(*p)
		if !ok {
			continue
		}
		msg.ClearInputBlobKey(p)
		if p.Image != nil {
			//lint:ignore SA1019 the old wire shape carries s3_key in image.extra
			c.sign(ctx, key, &p.Image.URL, &p.Image.Extra, &p.Image.Base64Data)
		}
	}
	for i := range m.AssistantGenMultiContent {
		p := &m.AssistantGenMultiContent[i]
		key, ok := msg.OutputBlobKey(*p)
		if !ok {
			continue
		}
		msg.ClearOutputBlobKey(p)
		if p.Image != nil {
			//lint:ignore SA1019 the old wire shape carries s3_key in image.extra
			c.sign(ctx, key, &p.Image.URL, &p.Image.Extra, &p.Image.Base64Data)
		}
	}
}

// sign records a blob image's key in Extra and shows it by its bytes when
// the deployment inlines (old downloadSingle sets no URL), else by its
// signed GET; an image that cannot be read falls back to the GET.
func (c *converter) sign(ctx context.Context, key string, url **string, extra *map[string]any, b64 **string) {
	*url = nil
	*extra = map[string]any{extraS3Key: key}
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

// inlined is the image's bytes when the deployment inlines, else nil.
func (c *converter) inlined(ctx context.Context, key string) []byte {
	if c.d.inline == nil {
		return nil
	}
	data, err := c.d.inline.HistoryBytes(ctx, c.p.Owner, key)
	if err != nil {
		c.d.log.WarnContext(ctx, "compat/sessions: inline image", "key", key, "err", err)
		return nil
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
