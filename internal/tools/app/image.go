package app

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // registers the GIF decoder for image.Decode
	"image/jpeg"
	"image/png"
	"path"
	"strings"

	_ "golang.org/x/image/webp" // registers the WebP decoder (910e189 internal/tools/read_image.go:16)
)

// The Read image limits follow Claude Code's Read (memory-1#82): what every
// vision API accepts and a model sees in full without downscaling again.
const (
	maxImageSide      = 2000
	maxImageBytes     = 512_000
	maxImageDecodeDim = 8000 // refuses decompression bombs before decoding
)

var imageExtensions = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

// readImage is an image within the limits: what the model, the display and
// the store all get. The original stays in the World.
type readImage struct {
	mime          string
	data          []byte
	width, height int
}

// fileExt is the lowercase extension of p, which may be a Windows path.
func fileExt(p string) string { return strings.ToLower(path.Ext(strings.ReplaceAll(p, `\`, "/"))) }

// isImagePath: a Read of p is an image read when p has an image extension,
// or no extension and image magic bytes.
func isImagePath(p string, head []byte) bool {
	ext := fileExt(p)
	return imageExtensions[ext] || (ext == "" && sniffImage(head) != "")
}

// sniffImage names the format by its magic bytes, "" for none Read takes.
func sniffImage(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// describeContent names what a file that should be an image holds.
func describeContent(data []byte) string {
	head := strings.ToLower(strings.TrimSpace(string(data[:min(len(data), 512)])))
	switch {
	case strings.HasPrefix(head, "<!doctype html"), strings.HasPrefix(head, "<html"):
		return "HTML"
	case strings.HasPrefix(head, "<?xml"), strings.HasPrefix(head, "<svg"):
		return "XML/SVG"
	case strings.HasPrefix(head, "{"), strings.HasPrefix(head, "["):
		return "JSON"
	case bytes.HasPrefix(data, []byte("%PDF")):
		return "PDF"
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return "ZIP"
	}
	return "bytes " + hex.EncodeToString(data[:min(len(data), 8)])
}

// checkImage refuses what is not an image Read can take, with the old
// wording.
func checkImage(display string, data []byte) error {
	switch {
	case len(data) == 0:
		return fmt.Errorf("image file is empty: %s", display)
	case sniffImage(data) == "":
		return fmt.Errorf("file has an image extension but its content is not a valid PNG/JPEG/GIF/WebP. Detected: %s",
			describeContent(data))
	}
	return nil
}

// fitImage returns data as an image within the limits. PNG and JPEG that
// fit pass through unchanged; anything else is decoded, scaled to fit and
// re-encoded as PNG, then JPEG of falling quality, then smaller again. A
// GIF always becomes PNG, an animated one its first frame. orig is the
// source size.
func fitImage(data []byte) (readImage, image.Config, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return readImage{}, cfg, fmt.Errorf("cannot decode image: %w", err)
	}
	if cfg.Width > maxImageDecodeDim || cfg.Height > maxImageDecodeDim {
		return readImage{}, cfg, fmt.Errorf("image is %dx%d; the largest Read accepts is %dx%d",
			cfg.Width, cfg.Height, maxImageDecodeDim, maxImageDecodeDim)
	}
	mime := sniffImage(data)
	if (mime == "image/png" || mime == "image/jpeg") && len(data) <= maxImageBytes &&
		cfg.Width <= maxImageSide && cfg.Height <= maxImageSide {
		return readImage{mime: mime, data: data, width: cfg.Width, height: cfg.Height}, cfg, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return readImage{}, cfg, fmt.Errorf("cannot decode image: %w", err)
	}
	rgba := toRGBA(src)
	w, h := fitWithin(cfg.Width, cfg.Height, maxImageSide)
	for {
		if out, ok := encodeWithin(scaleTo(rgba, w, h)); ok {
			out.width, out.height = w, h
			return out, cfg, nil
		}
		if w <= 1 && h <= 1 {
			return readImage{}, cfg, errImageIncompressible
		}
		w, h = max(w/2, 1), max(h/2, 1)
	}
}

var errImageIncompressible = fmt.Errorf("image cannot be compressed under %d bytes", maxImageBytes)

// fitWithin scales w×h down, keeping its aspect ratio, so neither side
// exceeds side.
func fitWithin(w, h, side int) (int, int) {
	if w <= side && h <= side {
		return w, h
	}
	if w >= h {
		return side, max(h*side/w, 1)
	}
	return max(w*side/h, 1), side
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

// encodeWithin tries PNG, then JPEG at falling quality over white (JPEG
// has no alpha), and reports false when none fits the byte budget.
func encodeWithin(img *image.RGBA) (readImage, bool) {
	var buf bytes.Buffer
	if (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img) == nil && buf.Len() <= maxImageBytes {
		return readImage{mime: "image/png", data: buf.Bytes()}, true
	}
	flat := image.NewRGBA(img.Bounds())
	draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, image.Point{}, draw.Over)
	for _, quality := range []int{80, 60, 40, 20} {
		buf.Reset()
		if jpeg.Encode(&buf, flat, &jpeg.Options{Quality: quality}) == nil && buf.Len() <= maxImageBytes {
			return readImage{mime: "image/jpeg", data: buf.Bytes()}, true
		}
	}
	return readImage{}, false
}

// imageSummary is the text the model reads beside the image. A scaled
// image says how to map coordinates back to the original.
func imageSummary(p string, img readImage, orig image.Config, size int64) string {
	s := fmt.Sprintf("Read image: %s (%dx%d, %s)", p, orig.Width, orig.Height, formatBytes(size))
	if img.width != orig.Width || img.height != orig.Height {
		s += fmt.Sprintf("\n[Image: original %dx%d, displayed at %dx%d. Multiply coordinates by %.2f to map to original image.]",
			orig.Width, orig.Height, img.width, img.height, float64(orig.Width)/float64(img.width))
	}
	return s
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}
