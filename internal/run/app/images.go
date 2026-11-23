package app

import (
	"context"
	"fmt"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/run/domain"
)

// ImageKeys is files' key-access check: whether owner may name key in a
// message. A refusal for any reason is false; err is a failure to check.
type ImageKeys interface {
	Allowed(ctx context.Context, owner kernel.OwnerID, key string) (bool, error)
}

// ImageModels is model's catalog: whether the owner's model takes image
// input, and its name for the refusal. A model whose catalog entry
// declares no input modalities takes images.
type ImageModels interface {
	AcceptsImages(ctx context.Context, owner kernel.OwnerID, id modeldomain.ModelID) (name string, ok bool, err error)
}

// imagesOf maps m's image parts to the domain's inputs. An image part that
// is neither inline bytes nor a blob reference is ErrUnsupportedContent.
func imagesOf(m *msg.Message) ([]domain.ImageInput, error) {
	if m == nil {
		return nil, nil
	}
	var out []domain.ImageInput
	for _, p := range m.UserInputMultiContent {
		if p.Type != "image_url" { // eino ChatMessagePartTypeImageURL
			continue
		}
		if p.Image == nil {
			return nil, fmt.Errorf("%w: image part without image", ErrUnsupportedContent)
		}
		c := p.Image.MessagePartCommon
		switch {
		case c.Base64Data != nil && c.URL != nil:
			return nil, fmt.Errorf("%w: image part cannot specify both data and url", ErrUnsupportedContent)
		case c.Base64Data != nil:
			out = append(out, domain.ImageInput{Source: domain.ImageBinary, Data: *c.Base64Data, MIME: c.MIMEType})
		case c.URL != nil:
			key, ok := msg.BlobKey(*c.URL)
			if !ok {
				return nil, fmt.Errorf("%w: image URL is not a stored object", ErrUnsupportedContent)
			}
			out = append(out, domain.ImageInput{Source: domain.ImageKey, Key: key, MIME: c.MIMEType})
		default:
			return nil, fmt.Errorf("%w: image part without data or key", ErrUnsupportedContent)
		}
	}
	return out, nil
}

// checkImages applies the admission image limits to m and checks each
// stored key's access; it reports whether m carries an image.
func (a *Admission) checkImages(ctx context.Context, owner kernel.OwnerID, m *msg.Message) (bool, error) {
	images, err := imagesOf(m)
	if err != nil || len(images) == 0 {
		return false, err
	}
	keys, err := domain.CheckImages(images)
	if err != nil {
		return true, err
	}
	for _, k := range keys {
		ok, err := a.keys.Allowed(ctx, owner, k)
		if err != nil {
			return true, err
		}
		if !ok {
			return true, domain.ErrImageKeyForbidden
		}
	}
	return true, nil
}

// checkModel refuses an image for a model that does not take images.
func (a *Admission) checkModel(ctx context.Context, owner kernel.OwnerID, c domain.ConfigSnapshot) error {
	cfg, err := agentapp.DecodeRunConfig(c.Body)
	if err != nil || cfg.Model == "" {
		return err
	}
	model, ok, err := a.models.AcceptsImages(ctx, owner, modeldomain.ModelID(cfg.Model))
	if err != nil || ok {
		return err
	}
	return fmt.Errorf("%w: model %s does not support image input", domain.ErrModelImageUnsupported, model)
}
