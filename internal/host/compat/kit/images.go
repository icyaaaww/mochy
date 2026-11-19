package kit

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// imageLimits checks a message's image parts one by one in the old order
// (old internal/api/chat.go parseRunAgentContent): a binary is counted,
// then its MIME and size, then the running total; an s3_key is checked
// for an empty or unsafe key, its owner and its MIME, then counted. The
// limits are run/domain.CheckImages', which admission applies again.
type imageLimits struct {
	n    int
	bins []rundomain.ImageInput
}

func (l *imageLimits) count() error {
	if l.n++; l.n > rundomain.MaxImages {
		return imageError(fmt.Errorf("%w: max %d", rundomain.ErrImageTooMany, rundomain.MaxImages))
	}
	return nil
}

// binary checks p and, over the binaries so far, the total: CheckImages
// passed the earlier ones, so its first error is p's own, then the total.
func (l *imageLimits) binary(p Part) error {
	if err := l.count(); err != nil {
		return err
	}
	l.bins = append(l.bins, rundomain.ImageInput{Source: rundomain.ImageBinary, Data: p.Data, MIME: p.MIME})
	if _, err := rundomain.CheckImages(l.bins); err != nil {
		return imageError(err)
	}
	return nil
}

// key is the old s3_key check: safe, under the caller's u/<owner>/ prefix
// (old ValidateS3KeyAccess), a whitelisted MIME, which p then names bare.
func (l *imageLimits) key(p *Part, owner kernel.OwnerID) error {
	switch {
	case p.Key == "":
		return BadInput(CodeInvalidContent, "s3_key content part has empty s3Key")
	case !filesdomain.SafeKey(p.Key):
		return BadInput(CodeInvalidContent, "invalid s3 key")
	case !filesdomain.OwnsKey(owner, p.Key):
		return BadInput(CodeForbidden, "%s", rundomain.ErrImageKeyForbidden)
	}
	bare, ok := rundomain.ImageMIME(p.MIME)
	if !ok {
		return imageError(fmt.Errorf("%w: %s", rundomain.ErrImageMIME, p.MIME))
	}
	p.MIME = bare
	return l.count()
}

// ImageStore stores a chat image by content (Files has it).
type ImageStore interface {
	PutImage(ctx context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error)
}

// Message is c as admission takes it. Without an image, or for a role
// other than the user's, it is the text alone, as old parseRunAgentMessage
// kept it. Otherwise each binary is stored by content and named by its
// key; one whose store fails stays inline as base64, as old
// UploadForStorage kept it. Admission checks the images again and the
// model.
func (c *Content) Message(ctx context.Context, s ImageStore, owner kernel.OwnerID) (*msg.Message, error) {
	if c.Role != "user" || !c.HasImage() {
		return &msg.Message{Role: c.Role, Content: c.Text}, nil
	}
	var parts wire.Parts
	for _, p := range c.Parts {
		switch {
		case !p.Image:
			parts = append(parts, wire.Text{Text: p.Text})
		case !p.Binary:
			parts = append(parts, wire.Image{Key: p.Key, Mime: p.MIME})
		default:
			data, mime, err := rundomain.DecodeImage(p.Data, p.MIME)
			if err != nil {
				return nil, imageError(err)
			}
			key, err := s.PutImage(ctx, owner, mime, bytes.NewReader(data))
			if err != nil {
				slog.WarnContext(ctx, "compat: image store failed, keeping base64", "err", err)
				parts = append(parts, wire.Image{Mime: mime, Data: base64.StdEncoding.EncodeToString(data)})
				continue
			}
			parts = append(parts, wire.Image{Key: key, Mime: mime})
		}
	}
	m, err := msg.UserInput(parts)
	if err != nil {
		return nil, fmt.Errorf("compat: image message: %w", err)
	}
	return m, nil
}

// imageCodes are the old 400 codes of the image errors (old
// internal/api/chat.go chatErrCode*). The old text is the error's from its
// sentinel on; strip drops the sentinel where the old text did not lead
// with it.
var imageCodes = []struct {
	err   error
	code  string
	strip bool
}{
	{err: rundomain.ErrImageTooMany, code: "binary_part_too_many"},
	{err: rundomain.ErrImageTooLarge, code: "binary_part_too_large"},
	{err: rundomain.ErrImageTotalTooLarge, code: "binary_total_too_large"},
	{err: rundomain.ErrImageMIMERequired, code: "binary_mime_required"},
	{err: rundomain.ErrImageMIME, code: "binary_mime_unsupported"},
	{err: rundomain.ErrImageEmpty, code: "binary_data_empty"},
	{err: rundomain.ErrImageDecode, code: "binary_decode_failed"},
	{err: rundomain.ErrImageFormat, code: CodeInvalidContent, strip: true},
	{err: rundomain.ErrImageKeyForbidden, code: CodeForbidden},
	{err: rundomain.ErrModelImageUnsupported, code: "model_image_unsupported", strip: true},
}

// ImageInput maps an image error, of parsing or of admission, to its old
// 400.
func ImageInput(err error) (*InputError, bool) {
	for _, c := range imageCodes {
		if !errors.Is(err, c.err) {
			continue
		}
		text := err.Error()
		if i := strings.Index(text, c.err.Error()); i >= 0 {
			text = text[i:]
		}
		if c.strip {
			text = strings.TrimPrefix(text, c.err.Error()+": ")
		}
		return &InputError{Code: c.code, Msg: text}, true
	}
	return nil, false
}

// imageError is err as its old 400, or err when it has none.
func imageError(err error) error {
	if ie, ok := ImageInput(err); ok {
		return ie
	}
	return err
}
