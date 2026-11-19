package domain

import (
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

// PreviewKind is how the file browser shows a file (old file_preview.go).
type PreviewKind string

const (
	PreviewText        PreviewKind = "text"
	PreviewMarkdown    PreviewKind = "markdown"
	PreviewImage       PreviewKind = "image"
	PreviewPDF         PreviewKind = "pdf"
	PreviewUnsupported PreviewKind = "unsupported"
)

// The preview limits: a text range and a whole image or PDF shown inline.
// A download has none.
const (
	MaxTextPreviewBytes  = 2 << 20
	MaxMediaPreviewBytes = 50 << 20
)

// Preview is a file's kind, the content type it is served with, and
// whether it can be shown.
type Preview struct {
	Kind        PreviewKind
	ContentType string
	Previewable bool
}

var unsupported = Preview{PreviewUnsupported, "application/octet-stream", false}

// PreviewFromName is a listed file's preview, judged by its extension
// only. An SVG is shown as its source text, never as an image.
func PreviewFromName(name string) Preview {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return Preview{PreviewMarkdown, "text/markdown; charset=utf-8", true}
	case ".png":
		return Preview{PreviewImage, "image/png", true}
	case ".jpg", ".jpeg":
		return Preview{PreviewImage, "image/jpeg", true}
	case ".gif":
		return Preview{PreviewImage, "image/gif", true}
	case ".webp":
		return Preview{PreviewImage, "image/webp", true}
	case ".bmp":
		return Preview{PreviewImage, "image/bmp", true}
	case ".pdf":
		return Preview{PreviewPDF, "application/pdf", true}
	case ".txt", ".text", ".log", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".csv", ".tsv",
		".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".vue", ".java", ".c", ".cc", ".cpp", ".h", ".hpp", ".rs", ".rb", ".php",
		".sh", ".zsh", ".bash", ".fish", ".sql", ".html", ".htm", ".xml", ".svg", ".css", ".scss", ".less", ".env", ".properties":
		return Preview{PreviewText, "text/plain; charset=utf-8", true}
	}
	return unsupported
}

// SniffPreview is a file's preview judged by its content (the first 512
// bytes): a PDF or a raster image by its magic, text when it is UTF-8, or
// non-binary under a text name (then GB18030). A name that says image or
// PDF over other content is not previewable, and an SVG is never an image.
func SniffPreview(name string, sample []byte) Preview { return sniff(name, false, sample) }

// SniffStoredPreview is SniffPreview for a file stored with a media type,
// as the cloud space keeps them: a text/ type counts as a text name.
func SniffStoredPreview(name, mediaType string, sample []byte) Preview {
	return sniff(name, strings.HasPrefix(mediaType, "text/"), sample)
}

func sniff(name string, textType bool, sample []byte) Preview {
	byName := PreviewFromName(name)
	explicitText := byName.Previewable || textType
	detected := http.DetectContentType(sample)
	if len(sample) >= 5 && string(sample[:5]) == "%PDF-" {
		return Preview{PreviewPDF, "application/pdf", true}
	}
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return Preview{PreviewImage, detected, true}
	}
	if byName.Kind == PreviewImage || byName.Kind == PreviewPDF {
		return unsupported
	}
	utf8Text := isNonBinary(sample) && utf8.Valid(withoutBOM(sample))
	if !utf8Text && !(explicitText && isNonBinary(sample)) {
		return unsupported
	}
	charset := "utf-8"
	if !utf8Text {
		charset = "gb18030"
	}
	switch {
	case byName.Kind == PreviewMarkdown:
		return Preview{PreviewMarkdown, "text/markdown; charset=" + charset, true}
	case explicitText, detected == "application/json", detected == "text/plain; charset=utf-8":
		return Preview{PreviewText, "text/plain; charset=" + charset, true}
	}
	return unsupported
}

func isNonBinary(sample []byte) bool {
	for _, b := range sample {
		if b == 0 || (b < 0x20 && b != '\t' && b != '\n' && b != '\r' && b != '\f' && b != '\b') {
			return false
		}
	}
	return true
}

func withoutBOM(sample []byte) []byte {
	if len(sample) >= 3 && string(sample[:3]) == "\xef\xbb\xbf" {
		return sample[3:]
	}
	return sample
}
