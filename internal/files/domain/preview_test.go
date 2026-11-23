package domain

import "testing"

// Port of internal/api/file_preview_test.go::
// TestSniffPreview_TextEncodingAndSpoofing, with the image magic and the
// spoofed names.
func TestSniffPreview(t *testing.T) {
	gb18030 := []byte{0xd6, 0xd0, 0xce, 0xc4}
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	for _, tc := range []struct {
		name   string
		sample []byte
		want   Preview
	}{
		{"notes.txt", gb18030, Preview{PreviewText, "text/plain; charset=gb18030", true}},
		{"README.md", gb18030, Preview{PreviewMarkdown, "text/markdown; charset=gb18030", true}},
		{"README.md", []byte("# hi"), Preview{PreviewMarkdown, "text/markdown; charset=utf-8", true}},
		{"fake.txt", []byte{'a', 0, 'b'}, unsupported},
		{"fake.png", []byte{'a', 0, 'b'}, unsupported},
		{"fake.pdf", []byte{'a', 0, 'b'}, unsupported},
		{"fake.png", []byte("just text"), unsupported},
		{"payload.svg", []byte("<svg><script>alert(1)</script></svg>"), Preview{PreviewText, "text/plain; charset=utf-8", true}},
		// The sniffer reads an SVG as text: it is never served as an image.
		{"noext", []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>"), Preview{PreviewText, "text/plain; charset=utf-8", true}},
		{"shot.bin", png, Preview{PreviewImage, "image/png", true}},
		{"doc", []byte("%PDF-1.7\n"), Preview{PreviewPDF, "application/pdf", true}},
		{"data", []byte(`{"a":1}`), Preview{PreviewText, "text/plain; charset=utf-8", true}},
		{"empty.txt", nil, Preview{PreviewText, "text/plain; charset=utf-8", true}},
		{"gbk-noext", gb18030, unsupported},
	} {
		if got := SniffPreview(tc.name, tc.sample); got != tc.want {
			t.Errorf("SniffPreview(%q, %q) = %+v, want %+v", tc.name, tc.sample, got, tc.want)
		}
	}
}

func TestPreviewFromName(t *testing.T) {
	for name, want := range map[string]PreviewKind{"a.MD": PreviewMarkdown, "a.jpeg": PreviewImage, "a.pdf": PreviewPDF,
		"a.svg": PreviewText, "Makefile": PreviewUnsupported, "a.tar.gz": PreviewUnsupported} {
		if got := PreviewFromName(name).Kind; got != want {
			t.Errorf("PreviewFromName(%q) = %s, want %s", name, got, want)
		}
	}
}
