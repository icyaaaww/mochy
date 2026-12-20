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
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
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

func checkFileKey(p *Part, owner kernel.OwnerID) error {
	switch {
	case p.Key == "":
		return BadInput(CodeInvalidContent, "file content part has empty key")
	case !filesdomain.SafeKey(p.Key):
		return BadInput(CodeInvalidContent, "invalid s3 key")
	case !filesdomain.OwnsKey(owner, p.Key):
		return BadInput(CodeForbidden, "%s", rundomain.ErrImageKeyForbidden)
	}
	return nil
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
	return c.message("image message", func(p Part) (wire.Image, error) {
		data, mime, err := rundomain.DecodeImage(p.Data, p.MIME)
		if err != nil {
			return wire.Image{}, imageError(err)
		}
		key, err := s.PutImage(ctx, owner, mime, bytes.NewReader(data))
		if err != nil {
			slog.WarnContext(ctx, "compat: image store failed, keeping base64", "err", err)
			return wire.Image{Mime: mime, Data: base64.StdEncoding.EncodeToString(data)}, nil
		}
		return wire.Image{Key: key, Mime: mime}, nil
	})
}

// Sent is c as the client sent it: Message before its images are stored,
// each binary's data and MIME as given, undecoded. Admission hashes it, so
// a retry, which sends the same bytes, is the same request whether or not
// its images were stored the first time. Message reports a binary that
// does not decode.
func (c *Content) Sent() (*msg.Message, error) {
	return c.message("sent message", func(p Part) (wire.Image, error) {
		return wire.Image{Mime: p.MIME, Data: p.Data}, nil
	})
}

// message is c as Message and Sent have it: the text alone without an
// image or for a role other than the user's, otherwise its parts in order
// with each binary as binary makes it. what names the message in the error
// of parts msg.UserInput refuses.
func (c *Content) message(what string, binary func(Part) (wire.Image, error)) (*msg.Message, error) {
	if c.Role != "user" || (!c.HasImage() && !c.HasFile()) {
		return &msg.Message{Role: c.Role, Content: c.Text}, nil
	}
	var parts wire.Parts
	for _, p := range c.Parts {
		switch {
		case p.File:
			parts = append(parts, wire.File{Key: p.Key, Name: p.Name, Mime: p.MIME, FileID: p.FileID, Size: p.Size})
		case !p.Image:
			parts = append(parts, wire.Text{Text: p.Text})
		case !p.Binary:
			parts = append(parts, wire.Image{Key: p.Key, Mime: p.MIME, FileID: p.FileID, Size: p.Size})
		default:
			img, err := binary(p)
			if err != nil {
				return nil, err
			}
			parts = append(parts, img)
		}
	}
	m, err := msg.UserInput(parts)
	if err != nil {
		return nil, fmt.Errorf("compat: %s: %w", what, err)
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
	{err: rundomain.ErrImageCorrupt, code: "image_corrupt"},
	{err: rundomain.ErrImagePixelsTooLarge, code: "image_pixels_too_large"},
	{err: rundomain.ErrImageFormat, code: CodeInvalidContent, strip: true},
	{err: rundomain.ErrImageKeyForbidden, code: CodeForbidden},
	{err: rundomain.ErrModelImageUnsupported, code: "model_image_unsupported", strip: true},
	{err: rundomain.ErrModelAgentUnsupported, code: "model_agent_unsupported", strip: true},
	{err: rundomain.ErrInvalidImageParams, code: "invalid_image_params", strip: true},
	{err: modeldomain.ErrInvalidImageParams, code: "invalid_image_params", strip: true},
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
