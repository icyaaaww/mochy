package domain

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Image input limits at admission, as the old chat decoder.
const (
	MaxImages          = 4
	MaxImageBytes      = 5 << 20
	MaxImageTotalBytes = 10 << 20
)

// Image errors; each is its own client code (compat maps them).
var (
	ErrImageTooMany          = errors.New("too many binary parts")
	ErrImageTooLarge         = errors.New("binary part too large")
	ErrImageTotalTooLarge    = errors.New("total binary data too large")
	ErrImageMIME             = errors.New("unsupported image mimeType")
	ErrImageMIMERequired     = errors.New("binary content mimeType is required")
	ErrImageEmpty            = errors.New("binary content data is empty")
	ErrImageDecode           = errors.New("invalid binary data")
	ErrImageCorrupt          = errors.New("invalid or corrupted image")
	ErrImagePixelsTooLarge   = errors.New("image dimensions exceed decode limit")
	ErrImageFormat           = errors.New("invalid content format")
	ErrImageKeyForbidden     = errors.New("invalid s3 key")
	ErrModelImageUnsupported = errors.New("model does not support image input")
	ErrModelAgentUnsupported = errors.New("model does not support agent mode")
	ErrInvalidImageParams    = errors.New("invalid image parameters")
)

// ImageMIME is the bare type of m and whether it may be an input image:
// files' chat image rule (files/domain.ImageMediaType).
func ImageMIME(m string) (string, bool) { return filesdomain.ImageMediaType(m) }

// ImageSource tells inline bytes from a stored object, and both from an
// image quoted from the conversation, which admission resolves to the
// stored object it names.
type ImageSource int

const (
	ImageBinary ImageSource = iota + 1
	ImageKey
	ImageQuote
)

// ImageInput is one image part of a message: Data is the base64 of a
// binary part (a data URL included), Key the object key of a stored one;
// a quote carries neither until admission resolves it.
type ImageInput struct {
	Source ImageSource
	Data   string
	Key    string
	MIME   string
	Quoted bool
}

// CheckImages applies the admission limits to a message's image parts, in
// order, and returns the keys the files key-access check must pass.
// Binary, key and quote parts count together toward MaxImages; only binary
// parts count toward the byte limits.
func CheckImages(images []ImageInput) ([]string, error) {
	var keys []string
	total := 0
	for i, img := range images {
		if i >= MaxImages {
			return nil, fmt.Errorf("%w: max %d", ErrImageTooMany, MaxImages)
		}
		switch img.Source {
		case ImageKey:
			key := strings.TrimSpace(img.Key)
			if key == "" {
				return nil, fmt.Errorf("%w: s3_key content part has empty s3Key", ErrImageFormat)
			}
			if _, ok := ImageMIME(img.MIME); !ok {
				return nil, fmt.Errorf("%w: %s", ErrImageMIME, img.MIME)
			}
			keys = append(keys, key)
		case ImageQuote:
		case ImageBinary:
			n, err := binarySize(img)
			if err != nil {
				return nil, err
			}
			if total += n; total > MaxImageTotalBytes {
				return nil, fmt.Errorf("%w: max %d bytes", ErrImageTotalTooLarge, MaxImageTotalBytes)
			}
		default:
			return nil, fmt.Errorf("%w: image part without data or key", ErrImageFormat)
		}
	}
	return keys, nil
}

// binarySize checks a binary part's MIME and returns its decoded size.
func binarySize(img ImageInput) (int, error) {
	data, _, err := binaryPart(img.Data, img.MIME)
	if err != nil {
		return 0, err
	}
	n, err := decodedSize(data, MaxImageBytes)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrImageDecode, err)
	}
	if n > MaxImageBytes {
		return 0, fmt.Errorf("%w: max %d bytes", ErrImageTooLarge, MaxImageBytes)
	}
	return n, nil
}

// binaryPart is a binary part's base64 and bare MIME: a data URL prefix
// stripped, its type applying when the part names none.
func binaryPart(data, mime string) (string, string, error) {
	data, mime, err := splitDataURL(strings.TrimSpace(data), strings.ToLower(strings.TrimSpace(mime)))
	if err != nil {
		return "", "", err
	}
	if mime == "" {
		return "", "", ErrImageMIMERequired
	}
	bare, ok := ImageMIME(mime)
	if !ok {
		return "", "", fmt.Errorf("%w: %s", ErrImageMIME, mime)
	}
	return data, bare, nil
}

// DecodeImage is a binary part's bytes and bare MIME, decoded under the
// first of the four base64 variants that decodes it (old chat decoder).
func DecodeImage(data, mime string) ([]byte, string, error) {
	data, mime, err := binaryPart(data, mime)
	if err != nil {
		return nil, "", err
	}
	b, err := DecodeBase64(data)
	return b, mime, err
}

// DecodeBase64 is data decoded under the first of the four base64 variants
// that decodes it (old decodeBase64Flexible); ErrImageDecode otherwise.
func DecodeBase64(data string) ([]byte, error) {
	b, err := kernel.DecodeBase64(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrImageDecode, err)
	}
	return b, nil
}

// base64Variants are the encodings the old decoder tried, in order.
var base64Variants = []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding}

// splitDataURL strips a base64 data URL prefix; its MIME applies only when
// the part names none.
func splitDataURL(raw, mime string) (string, string, error) {
	if raw == "" {
		return "", "", ErrImageEmpty
	}
	if !strings.HasPrefix(raw, "data:") {
		return raw, mime, nil
	}
	end := strings.Index(raw, ",")
	if end <= 0 {
		return "", "", fmt.Errorf("%w: invalid data url", ErrImageFormat)
	}
	prefix := strings.ToLower(raw[:end])
	if !strings.Contains(prefix, ";base64") {
		return "", "", fmt.Errorf("%w: data url must be base64 encoded", ErrImageFormat)
	}
	if mime == "" {
		mime = strings.TrimSuffix(strings.TrimPrefix(prefix, "data:"), ";base64")
	}
	return raw[end+1:], mime, nil
}

// decodedSize is the decoded length of data under the first of the four
// base64 variants that decodes it, counting no further than past limit.
func decodedSize(data string, limit int) (int, error) {
	var err error
	for _, enc := range base64Variants {
		var n int
		if n, err = sizeWith(enc, data, limit); err == nil {
			return n, nil
		}
	}
	return 0, err
}

func sizeWith(enc *base64.Encoding, data string, limit int) (int, error) {
	d := base64.NewDecoder(enc, strings.NewReader(data))
	buf := make([]byte, 32<<10)
	total := 0
	for {
		n, err := d.Read(buf)
		if total += n; total > limit {
			return total, nil
		}
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return 0, err
		}
	}
}
