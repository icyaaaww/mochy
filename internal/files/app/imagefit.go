package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif" // registers the GIF decoder for image.Decode and DecodeConfig
	"image/jpeg"
	"image/png"
	"io"
	"math"

	_ "golang.org/x/image/webp" // registers the WebP decoder for image.Decode and DecodeConfig

	"github.com/mochyai/mochy/internal/files/domain"
)

// imageFitSem bounds concurrent full-image decode/resize/encode work in this
// process so simultaneous large images cannot exhaust memory. Small passthrough
// images only read headers and never acquire it.
var imageFitSem = make(chan struct{}, 1)

// ImageFitLimits configures FitImage for a caller (model inline delivery or the
// Read tool).
type ImageFitLimits struct {
	MaxBytes         int64
	MaxSide          int
	MaxArea          int64
	MaxDecodeDim     int
	MaxDecodePixels  int64
	PassthroughMIMEs map[string]bool
}

// FittedImage is the output of FitImage. OrigWidth and OrigHeight carry the
// EXIF-oriented source dimensions; Width and Height carry the fitted dimensions.
type FittedImage struct {
	MIME        string
	Data        []byte
	Width       int
	Height      int
	OrigWidth   int
	OrigHeight  int
	Passthrough bool
}

// Resized reports whether FitImage actually downscaled the source image.
func (f FittedImage) Resized() bool {
	return !f.Passthrough && (f.Width != f.OrigWidth || f.Height != f.OrigHeight)
}

// ImageProbe is the header metadata verified by ProbeImageStream / ProbeImageBytes.
type ImageProbe struct {
	Format string
	MIME   string
	Width  int
	Height int
}

var inlinePassthroughMIMEs = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

// InlineFitLimits returns the fitting limits for model inline image delivery.
// A zero or negative maxBytes defaults to domain.MaxInlineFitBytes (3.5 MiB).
func InlineFitLimits(maxBytes int64) ImageFitLimits {
	if maxBytes <= 0 {
		maxBytes = domain.MaxInlineFitBytes
	}
	return ImageFitLimits{
		MaxBytes:         maxBytes,
		MaxSide:          domain.MaxInlineSide,
		MaxArea:          domain.InlineTargetArea,
		MaxDecodePixels:  domain.MaxDecodePixels,
		PassthroughMIMEs: inlinePassthroughMIMEs,
	}
}

// PureImageFitLimits returns the fitting limits for pure-image model reference
// images: passthrough honors the model's byte cap without applying chat's
// 8000px side or 3072^2 area caps, while still guarding against pixel bombs.
func PureImageFitLimits(maxBytes int64) ImageFitLimits {
	if maxBytes <= 0 {
		maxBytes = domain.MaxInlineBytes
	}
	return ImageFitLimits{
		MaxBytes:         maxBytes,
		MaxDecodePixels:  domain.MaxDecodePixels,
		PassthroughMIMEs: inlinePassthroughMIMEs,
	}
}

// ProbeImageStream parses an image header from r without a fixed small-prefix
// cap (so large EXIF segments do not cause false failures) and verifies its
// format and pixel count against domain.MaxDecodePixels.
func ProbeImageStream(r io.Reader) (probe ImageProbe, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			probe = ImageProbe{}
			err = fmt.Errorf("%w: decoder panic: %v", domain.ErrImageDecode, rec)
		}
	}()
	cfg, format, err := image.DecodeConfig(io.LimitReader(r, domain.MaxFitSourceBytes))
	if err != nil {
		return ImageProbe{}, fmt.Errorf("%w: %w", domain.ErrImageDecode, err)
	}
	mime := formatToMIME(format)
	if mime == "" || cfg.Width <= 0 || cfg.Height <= 0 {
		return ImageProbe{}, fmt.Errorf("%w: unsupported format %q", domain.ErrImageDecode, format)
	}
	if int64(cfg.Width)*int64(cfg.Height) > domain.MaxDecodePixels {
		return ImageProbe{}, &domain.ImagePixelsError{Width: cfg.Width, Height: cfg.Height, Limit: domain.MaxDecodePixels}
	}
	return ImageProbe{Format: format, MIME: mime, Width: cfg.Width, Height: cfg.Height}, nil
}

// ProbeImageBytes verifies an in-memory image header and pixel count.
func ProbeImageBytes(data []byte) (ImageProbe, error) {
	return ProbeImageStream(bytes.NewReader(data))
}

// FitImage returns data fitted within limits. Images whose format is allowed by
// limits.PassthroughMIMEs and whose byte size and sides already fit pass through
// unchanged after header and structural completeness validation without
// acquiring the decode semaphore. Otherwise FitImage acquires the process-wide
// semaphore (honoring ctx), decodes (first frame for GIF), scales before
// applying JPEG EXIF orientation (avoiding a full-resolution oriented copy),
// and re-encodes (keeping PNG for transparent images, skipping PNG when the
// source is JPEG or opaque WebP).
func FitImage(ctx context.Context, data []byte, limits ImageFitLimits) (out FittedImage, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			out = FittedImage{}
			err = fmt.Errorf("%w: decoder panic: %v", domain.ErrImageDecode, rec)
		}
	}()
	if err := ctx.Err(); err != nil {
		return FittedImage{}, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return FittedImage{}, fmt.Errorf("%w: %w", domain.ErrImageDecode, err)
	}
	mime := formatToMIME(format)
	if mime == "" || cfg.Width <= 0 || cfg.Height <= 0 {
		return FittedImage{}, fmt.Errorf("%w: unsupported format %q", domain.ErrImageDecode, format)
	}
	orient := 1
	if mime == "image/jpeg" {
		orient = exifOrientation(data)
	}
	origW, origH := orientedDims(cfg.Width, cfg.Height, orient)
	if limits.MaxDecodeDim > 0 && (origW > limits.MaxDecodeDim || origH > limits.MaxDecodeDim) {
		return FittedImage{}, &domain.ImagePixelsError{Width: origW, Height: origH, MaxDim: limits.MaxDecodeDim}
	}
	if limits.MaxDecodePixels > 0 && int64(origW)*int64(origH) > limits.MaxDecodePixels {
		return FittedImage{}, &domain.ImagePixelsError{Width: origW, Height: origH, Limit: limits.MaxDecodePixels}
	}
	if limits.PassthroughMIMEs[mime] &&
		(limits.MaxBytes <= 0 || int64(len(data)) <= limits.MaxBytes) &&
		(limits.MaxSide <= 0 || (origW <= limits.MaxSide && origH <= limits.MaxSide)) {
		if err := checkImageStructure(mime, data); err != nil {
			return FittedImage{}, err
		}
		return FittedImage{
			MIME:        mime,
			Data:        data,
			Width:       origW,
			Height:      origH,
			OrigWidth:   origW,
			OrigHeight:  origH,
			Passthrough: true,
		}, nil
	}

	release, err := acquireImageFit(ctx)
	if err != nil {
		return FittedImage{}, err
	}
	defer release()

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return FittedImage{}, fmt.Errorf("%w: %w", domain.ErrImageDecode, err)
	}
	base := toRGBA(src)
	hasAlpha := mime != "image/jpeg" && !base.Opaque()
	actualOrigW, actualOrigH := orientedDims(base.Bounds().Dx(), base.Bounds().Dy(), orient)
	w, h := fitDimensions(actualOrigW, actualOrigH, limits.MaxSide, limits.MaxArea)

	for {
		if err := ctx.Err(); err != nil {
			return FittedImage{}, err
		}
		// Scale before EXIF rotation so large rotated photos never allocate a
		// second full-resolution RGBA buffer.
		sw, sh := orientedDims(w, h, orient)
		oriented := applyOrientation(scaleTo(base, sw, sh), orient)
		if encoded, outMIME, ok := encodeFitted(oriented, mime, limits.MaxBytes, hasAlpha); ok {
			return FittedImage{
				MIME:       outMIME,
				Data:       encoded,
				Width:      w,
				Height:     h,
				OrigWidth:  actualOrigW,
				OrigHeight: actualOrigH,
			}, nil
		}
		if w <= 1 && h <= 1 {
			return FittedImage{}, fmt.Errorf("%w (%d bytes)", domain.ErrImageIncompressible, limits.MaxBytes)
		}
		nw, nh := max(w*3/4, 1), max(h*3/4, 1)
		if nw == w && w > 1 {
			nw = w - 1
		}
		if nh == h && h > 1 {
			nh = h - 1
		}
		w, h = nw, nh
	}
}

func acquireImageFit(ctx context.Context) (func(), error) {
	select {
	case imageFitSem <- struct{}{}:
		return func() { <-imageFitSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func formatToMIME(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	default:
		return ""
	}
}

func orientedDims(w, h, orient int) (int, int) {
	if orient >= 5 && orient <= 8 {
		return h, w
	}
	return w, h
}

func fitDimensions(w, h, maxSide int, maxArea int64) (int, int) {
	if maxSide > 0 && (w > maxSide || h > maxSide) {
		if w >= h {
			w, h = maxSide, max(h*maxSide/w, 1)
		} else {
			w, h = max(w*maxSide/h, 1), maxSide
		}
	}
	if maxArea > 0 && int64(w)*int64(h) > maxArea {
		scale := math.Sqrt(float64(maxArea) / float64(int64(w)*int64(h)))
		w = max(int(math.Floor(float64(w)*scale)), 1)
		h = max(int(math.Floor(float64(h)*scale)), 1)
	}
	return w, h
}

func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok && r.Bounds().Min == (image.Point{}) {
		return r
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// scaleTo downsamples src to w×h by averaging the source box of each
// destination pixel; it is never asked to enlarge.
func scaleTo(src *image.RGBA, w, h int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	if sw == w && sh == h {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := range w {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride+x0*4 : sy*src.Stride+x1*4]
				for i := 0; i < len(row); i += 4 {
					sum[0] += int(row[i])
					sum[1] += int(row[i+1])
					sum[2] += int(row[i+2])
					sum[3] += int(row[i+3])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			o := y*dst.Stride + x*4
			for i := range 4 {
				dst.Pix[o+i] = uint8(sum[i] / n)
			}
		}
	}
	return dst
}

// encodeFitted encodes img within maxBytes. Images with transparency only use
// PNG so alpha is never flattened onto white; opaque JPEG and WebP sources skip
// PNG and go straight to JPEG. Returned bytes are cloned so smaller JPEG
// outputs never pin an oversized PNG buffer in memory or the inline LRU.
func encodeFitted(img *image.RGBA, srcMIME string, maxBytes int64, hasAlpha bool) ([]byte, string, bool) {
	var buf bytes.Buffer
	if hasAlpha || (srcMIME != "image/jpeg" && srcMIME != "image/webp") {
		if (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&buf, img) == nil &&
			(maxBytes <= 0 || int64(buf.Len()) <= maxBytes) {
			return bytes.Clone(buf.Bytes()), "image/png", true
		}
		if hasAlpha {
			return nil, "", false
		}
	}
	for _, quality := range []int{85, 75, 65, 50, 35, 20} {
		buf.Reset()
		if jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}) == nil &&
			(maxBytes <= 0 || int64(buf.Len()) <= maxBytes) {
			return bytes.Clone(buf.Bytes()), "image/jpeg", true
		}
	}
	return nil, "", false
}

// checkImageStructure performs a zero-pixel-allocation container completeness
// check so truncated images with a valid header are caught on the passthrough
// path without acquiring the decode semaphore.
func checkImageStructure(mime string, data []byte) error {
	switch mime {
	case "image/png":
		if len(data) < 8 {
			return fmt.Errorf("%w: truncated png", domain.ErrImageDecode)
		}
		for pos := 8; pos+12 <= len(data); {
			n := int(binary.BigEndian.Uint32(data[pos : pos+4]))
			ctype := string(data[pos+4 : pos+8])
			if n < 0 || pos+12+n > len(data) {
				return fmt.Errorf("%w: truncated png chunk %q", domain.ErrImageDecode, ctype)
			}
			if ctype == "IEND" {
				return nil
			}
			pos += 12 + n
		}
		return fmt.Errorf("%w: missing png IEND", domain.ErrImageDecode)
	case "image/webp":
		if len(data) < 12 {
			return fmt.Errorf("%w: truncated webp", domain.ErrImageDecode)
		}
		riffSize := int64(binary.LittleEndian.Uint32(data[4:8]))
		if int64(len(data)) < 8+riffSize {
			return fmt.Errorf("%w: truncated webp payload", domain.ErrImageDecode)
		}
		return nil
	case "image/gif":
		trimmed := bytes.TrimRight(data, "\x00 \t\r\n")
		if len(trimmed) == 0 || trimmed[len(trimmed)-1] != 0x3B {
			return fmt.Errorf("%w: missing gif trailer", domain.ErrImageDecode)
		}
		return nil
	case "image/jpeg":
		if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
			return fmt.Errorf("%w: invalid jpeg header", domain.ErrImageDecode)
		}
		for i := 2; i < len(data); {
			for i < len(data) && data[i] == 0xFF {
				i++
			}
			if i >= len(data) {
				break
			}
			marker := data[i]
			i++
			if marker == 0xD9 {
				return fmt.Errorf("%w: jpeg ended before scan", domain.ErrImageDecode)
			}
			if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD8) {
				continue
			}
			if i+2 > len(data) {
				return fmt.Errorf("%w: truncated jpeg segment", domain.ErrImageDecode)
			}
			segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
			if segLen < 2 || i+segLen > len(data) {
				return fmt.Errorf("%w: truncated jpeg segment", domain.ErrImageDecode)
			}
			i += segLen
			if marker == 0xDA { // SOS: scan entropy stream for EOI (0xFF 0xD9)
				for j := i; j+1 < len(data); j++ {
					if data[j] == 0xFF && data[j+1] == 0xD9 {
						return nil
					}
				}
				return fmt.Errorf("%w: truncated jpeg (missing EOI)", domain.ErrImageDecode)
			}
		}
		return fmt.Errorf("%w: truncated jpeg", domain.ErrImageDecode)
	default:
		return nil
	}
}

// exifOrientation scans a JPEG's APP1 EXIF segment for the Orientation tag
// (0x0112) without external dependencies. Returns 1 when absent or malformed.
func exifOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i < len(data); {
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return 1
		}
		marker := data[i]
		i++
		if marker == 0xDA || marker == 0xD9 { // SOS or EOI
			return 1
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD8) {
			continue
		}
		if i+2 > len(data) {
			return 1
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			return 1
		}
		payload := data[i+2 : i+segLen]
		i += segLen
		if marker != 0xE1 || len(payload) < 14 || !bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
			continue
		}
		return parseTIFFOrientation(payload[6:])
	}
	return 1
}

func parseTIFFOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		bo = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	ifd := int(bo.Uint32(tiff[4:8]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	count := int(bo.Uint16(tiff[ifd : ifd+2]))
	for e := 0; e < count; e++ {
		off := ifd + 2 + e*12
		if off+12 > len(tiff) {
			return 1
		}
		tag := bo.Uint16(tiff[off : off+2])
		typ := bo.Uint16(tiff[off+2 : off+4])
		cnt := bo.Uint32(tiff[off+4 : off+8])
		if tag == 0x0112 && typ == 3 && cnt == 1 {
			v := int(bo.Uint16(tiff[off+8 : off+10]))
			if v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

func applyOrientation(src *image.RGBA, orient int) *image.RGBA {
	if orient <= 1 || orient > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := orientedDims(w, h, orient)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch orient {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			so := y*src.Stride + x*4
			do := dy*dst.Stride + dx*4
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}
