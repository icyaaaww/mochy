package kernel

import "bytes"

// SniffImage names an image's format by its magic bytes, "" when it is not
// one the server accepts. The set is PNG, JPEG, GIF and WebP: what the
// integrated image models return and what vision models take back as
// input. Bytes are checked once, where they enter the server, so every path
// takes or refuses a format alike and later layers trust it; an image a
// model returns outside the set is refused there, already paid for, rather
// than stored where no reader can use it.
func SniffImage(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}
