package domain

import filesdomain "github.com/mochyai/mochy/internal/files/domain"

// PreviewKind aliases files/domain.PreviewKind while compatibility handlers
// still reference preview helpers through environment/domain.
type PreviewKind = filesdomain.PreviewKind

const (
	PreviewText        = filesdomain.PreviewText
	PreviewMarkdown    = filesdomain.PreviewMarkdown
	PreviewImage       = filesdomain.PreviewImage
	PreviewPDF         = filesdomain.PreviewPDF
	PreviewUnsupported = filesdomain.PreviewUnsupported
)

const (
	MaxTextPreviewBytes  = filesdomain.MaxTextPreviewBytes
	MaxMediaPreviewBytes = filesdomain.MaxMediaPreviewBytes
)

// Preview aliases files/domain.Preview.
type Preview = filesdomain.Preview

// PreviewFromName delegates to files/domain.PreviewFromName.
func PreviewFromName(name string) Preview { return filesdomain.PreviewFromName(name) }

// SniffPreview delegates to files/domain.SniffPreview.
func SniffPreview(name string, sample []byte) Preview { return filesdomain.SniffPreview(name, sample) }

// SniffStoredPreview delegates to files/domain.SniffStoredPreview.
func SniffStoredPreview(name, mediaType string, sample []byte) Preview {
	return filesdomain.SniffStoredPreview(name, mediaType, sample)
}
