package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg"
)

// signedURLTTL covers one request, including a slow upstream fetch.
const signedURLTTL = 15 * time.Minute

// textImageLost replaces a tool result image that cannot be read (old
// toolModelShape).
const textImageLost = "\n[An image of this result could not be loaded.]"

// mediaState is one call's media memory, shared by every round and
// failover attempt of a Bound: each blob is read once (model rows 58, 79),
// and a channel that refused a link gets images inline from then on (row
// 54).
type mediaState struct {
	mu      sync.Mutex
	data    map[string]inlined
	refused map[domain.ChannelID]bool
}

type inlined struct{ b64, mime string }

func (s *mediaState) refuse(ch domain.ChannelID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused == nil {
		s.refused = map[domain.ChannelID]bool{}
	}
	s.refused[ch] = true
}

func (s *mediaState) refusedBy(ch domain.ChannelID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refused[ch]
}

// read returns key's bytes as base64, reading it at most once per call.
func (c *call) read(ctx context.Context, key string) (inlined, error) {
	s := &c.media
	s.mu.Lock()
	v, ok := s.data[key]
	s.mu.Unlock()
	if ok {
		return v, nil
	}
	data, mime, err := c.r.images.Read(ctx, c.spec.Owner, key)
	if err != nil {
		return inlined{}, err
	}
	v = inlined{b64: base64.StdEncoding.EncodeToString(data), mime: mime}
	s.mu.Lock()
	if s.data == nil {
		s.data = map[string]inlined{}
	}
	s.data[key] = v
	s.mu.Unlock()
	return v, nil
}

// prepare shapes input for cand and replaces its blob references
// (D-model-16, D-model-27): a tool result's images always inline; a user's
// inline when the channel asks, the deployment has no public URL, the
// format takes no image URLs, or the channel refused a link this call, and
// are signed links otherwise. linked reports whether a signed link was
// sent. Changed messages are copies; input is never mutated.
func (c *call) prepare(ctx context.Context, cand domain.Candidate, input []*schema.Message) (
	out []*schema.Message, linked bool, err error) {
	canLink := c.r.linksImages(cand)
	multipartPure := c.caps.IsPureImage() && domain.TraitsOf(cand.Format).PureImageInlineRef
	inline := cand.InlineImages || !canLink || multipartPure || c.media.refusedBy(cand.Channel)
	strict := c.caps.IsPureImage()
	out = shapeForModel(input)
	copied := false
	for i, m := range out {
		if !hasBlob(m) {
			continue
		}
		if !copied {
			out, copied = slices.Clone(out), true
		}
		if m.Role == schema.Tool {
			out[i] = c.toolShape(ctx, m)
			continue
		}
		u := &userMedia{c: c, inline: inline, canLink: canLink, strict: strict}
		if out[i], err = rewrite(m, u.resolve(ctx)); err != nil {
			return nil, false, err
		}
		linked = linked || u.linked
	}
	return out, linked, nil
}

// linksImages reports whether cand can send a user's stored image as a
// signed link: the deployment's URLs are public and the format takes image
// URLs. Only so does an image too large to inline reach the upstream.
func (r *Router) linksImages(cand domain.Candidate) bool {
	return !domain.InlineImage(r.publicURL, domain.TraitsOf(cand.Format).ImageURL)
}

type userMedia struct {
	c                       *call
	inline, canLink, strict bool
	linked                  bool
}

// resolve inlines or signs one part. A failed read keeps a link when one
// is possible (old TestInlineImages_KeepsTheLinkWhenTheDownloadFails); a
// failed signing inlines instead (model row 65). For pure-image edits (strict),
// an unreadable reference image fails immediately so an edit is never silently
// downgraded into text-to-image or missing a reference. For other models, an
// image neither way resolves is logged and sent with neither link nor data.
func (u *userMedia) resolve(ctx context.Context) func(string, *schema.MessagePartCommon) error {
	return func(key string, p *schema.MessagePartCommon) error {
		err := u.place(ctx, p, key)
		if err != nil {
			if u.strict {
				return fmt.Errorf("model: load reference image %s: %w", key, err)
			}
			slog.WarnContext(ctx, "model: image left unresolved", "key", key, "err", err)
			p.URL = nil
		}
		return nil
	}
}

// place puts key's bytes or a signed link in p, as resolve says.
func (u *userMedia) place(ctx context.Context, p *schema.MessagePartCommon, key string) error {
	var rerr error
	if u.inline || !u.canLink {
		if rerr = u.inlinePart(ctx, p, key); rerr == nil || !u.canLink || u.strict {
			return rerr
		}
	}
	url, err := u.c.r.images.SignedURL(ctx, u.c.spec.Owner, key, signedURLTTL)
	switch {
	case err == nil:
		p.URL, u.linked = &url, true
		return nil
	case rerr != nil:
		return errors.Join(rerr, err)
	}
	if rerr = u.inlinePart(ctx, p, key); rerr != nil {
		return errors.Join(err, rerr)
	}
	return nil
}

// inlinePart puts key's bytes in p.
func (u *userMedia) inlinePart(ctx context.Context, p *schema.MessagePartCommon, key string) error {
	v, err := u.c.read(ctx, key)
	if err == nil {
		p.URL, p.Base64Data, p.MIMEType = nil, &v.b64, mimeOr(p.MIMEType, v.mime)
	}
	return err
}

func mimeOr(stored, read string) string {
	if stored != "" {
		return stored
	}
	return read
}

// toolShape is how a model receives a tool result with images (old
// toolModelShape): no Content, its text then its images, each base64 and
// nothing else, so every round sends the same bytes. An image that cannot
// be read is said in the text instead.
func (c *call) toolShape(ctx context.Context, m *schema.Message) *schema.Message {
	var text strings.Builder
	text.WriteString(m.Content)
	var images []schema.MessageInputPart
	for _, p := range m.UserInputMultiContent {
		switch {
		case p.Type == schema.ChatMessagePartTypeText:
			text.WriteString(p.Text)
		case p.Image == nil:
			continue
		default:
			key, ok := msg.InputBlobKey(p)
			if !ok {
				images = append(images, p)
				continue
			}
			v, err := c.read(ctx, key)
			if err != nil {
				text.WriteString(textImageLost)
				continue
			}
			images = append(images, schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{
					Base64Data: &v.b64, MIMEType: mimeOr(p.Image.MIMEType, v.mime)}}})
		}
	}
	s := *m
	s.Content = ""
	s.UserInputMultiContent = append([]schema.MessageInputPart{
		{Type: schema.ChatMessagePartTypeText, Text: text.String()}}, images...)
	return &s
}

func hasBlob(m *schema.Message) bool {
	for _, p := range m.UserInputMultiContent {
		if _, ok := msg.InputBlobKey(p); ok {
			return true
		}
	}
	for _, p := range m.AssistantGenMultiContent {
		if _, ok := msg.OutputBlobKey(p); ok {
			return true
		}
	}
	return false
}

// rewrite copies m deep enough that resolve may change its media parts,
// clearing internal blob keys on both input and output parts before resolving
// so they can never leak to an upstream model.
func rewrite(m *schema.Message, resolve func(string, *schema.MessagePartCommon) error) (*schema.Message, error) {
	c := *m
	if len(m.UserInputMultiContent) > 0 {
		c.UserInputMultiContent = slices.Clone(m.UserInputMultiContent)
		for i := range c.UserInputMultiContent {
			p := &c.UserInputMultiContent[i]
			key, ok := msg.InputBlobKey(*p)
			if !ok {
				continue
			}
			msg.ClearInputBlobKey(p)
			if p.Image != nil {
				img := *p.Image
				if err := resolve(key, &img.MessagePartCommon); err != nil {
					return nil, err
				}
				p.Image = &img
			}
			if p.File != nil {
				file := *p.File
				if err := resolve(key, &file.MessagePartCommon); err != nil {
					return nil, err
				}
				p.File = &file
			}
		}
	}
	if len(m.AssistantGenMultiContent) > 0 {
		c.AssistantGenMultiContent = slices.Clone(m.AssistantGenMultiContent)
		for i := range c.AssistantGenMultiContent {
			p := &c.AssistantGenMultiContent[i]
			key, ok := msg.OutputBlobKey(*p)
			if !ok {
				continue
			}
			msg.ClearOutputBlobKey(p)
			if p.Image != nil {
				img := *p.Image
				if err := resolve(key, &img.MessagePartCommon); err != nil {
					return nil, err
				}
				p.Image = &img
			}
		}
	}
	return &c, nil
}
