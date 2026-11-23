package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// storeImages validates image parts and persists inline base64 images via
// Files.PutImage so stored messages reference content-addressed blob keys
// instead of embedding raw base64 payloads. If PutImage fails transiently,
// the normalized base64 payload stays inline.
func (h *handler) storeImages(ctx context.Context, owner kernel.OwnerID, m *msg.Message) error {
	if m == nil || len(m.UserInputMultiContent) == 0 {
		return nil
	}
	var inputs []domain.ImageInput
	for _, p := range m.UserInputMultiContent {
		if p.Type != "image_url" {
			continue
		}
		if p.Image == nil {
			return fmt.Errorf("%w: image part without image", app.ErrUnsupportedContent)
		}
		c := p.Image.MessagePartCommon
		switch {
		case c.Base64Data != nil && c.URL != nil:
			return fmt.Errorf("%w: image part cannot specify both data and url", app.ErrUnsupportedContent)
		case c.Base64Data != nil:
			inputs = append(inputs, domain.ImageInput{Source: domain.ImageBinary, Data: *c.Base64Data, MIME: c.MIMEType})
		case c.URL != nil:
			key, ok := msg.BlobKey(*c.URL)
			if !ok {
				return fmt.Errorf("%w: image URL is not a stored object", app.ErrUnsupportedContent)
			}
			inputs = append(inputs, domain.ImageInput{Source: domain.ImageKey, Key: key, MIME: c.MIMEType})
		default:
			return fmt.Errorf("%w: image part without data or key", app.ErrUnsupportedContent)
		}
	}
	if len(inputs) == 0 {
		return nil
	}
	if _, err := domain.CheckImages(inputs); err != nil {
		return err
	}
	if h.files == nil {
		return nil
	}
	for i := range m.UserInputMultiContent {
		p := &m.UserInputMultiContent[i]
		if p.Type != "image_url" || p.Image == nil || p.Image.Base64Data == nil || p.Image.URL != nil {
			continue
		}
		data, mime, err := domain.DecodeImage(*p.Image.Base64Data, p.Image.MIMEType)
		if err != nil {
			return err
		}
		key, err := h.files.PutImage(ctx, owner, mime, bytes.NewReader(data))
		if err != nil {
			h.log.WarnContext(ctx, "run/httpapi: image store failed, keeping base64", "err", err)
			encoded := base64.StdEncoding.EncodeToString(data)
			p.Image.Base64Data = &encoded
			p.Image.MIMEType = mime
			continue
		}
		u := msg.BlobURL(key)
		p.Image.Base64Data = nil
		p.Image.URL = &u
		p.Image.MIMEType = mime
	}
	return nil
}

// prepareAgent clones sel and normalizes its model reference (key/name -> ID)
// and inline tool groups (dropping unoffered legacy aliases).
func (h *handler) prepareAgent(ctx context.Context, owner kernel.OwnerID, sel *app.AgentSelection) (*app.AgentSelection, error) {
	if sel == nil {
		return nil, nil
	}
	cp := *sel
	if sel.Inline != nil {
		in := *sel.Inline
		in.Tools = append([]string(nil), sel.Inline.Tools...)
		in.Skills = append([]string(nil), sel.Inline.Skills...)
		if h.tools != nil && len(in.Tools) > 0 {
			in.Tools = filterRunGroups(h.tools.Groups(), in.Tools)
		}
		cp.Inline = &in
	}
	if cp.Model != "" && h.models != nil {
		entries, err := h.models.List(ctx, owner)
		if err != nil {
			return nil, err
		}
		if m := modelapp.FindModel(entries, cp.Model); m != nil {
			cp.Model = string(m.ID)
		}
	}
	return &cp, nil
}

// filterRunGroups drops unoffered alias group names and deduplicates tools.
func filterRunGroups(offered, tools []string) []string {
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		if _, alias := toolsdomain.GroupAliases[t]; alias {
			hasAny := slices.ContainsFunc(toolsdomain.ExpandGroups([]string{t}), func(g string) bool {
				return slices.Contains(offered, g)
			})
			if !hasAny {
				continue
			}
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// trimmedMachine trims an optional mount field; nil keeps the branch mount,
// "" unmounts.
func trimmedMachine(s *string) *kernel.MachineID {
	if s == nil {
		return nil
	}
	m := kernel.MachineID(strings.TrimSpace(*s))
	return &m
}
