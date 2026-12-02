package kernel

import "testing"

func TestSniffImage(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want string
	}{
		{"png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", "image/png"},
		{"jpeg", "\xFF\xD8\xFF\xE0\x00\x10JFIF", "image/jpeg"},
		{"gif87a", "GIF87a\x01\x00\x01\x00", "image/gif"},
		{"gif89a", "GIF89a\x01\x00\x01\x00", "image/gif"},
		{"webp", "RIFF\x10\x00\x00\x00WEBPVP8 ", "image/webp"},
		{"avif", "\x00\x00\x00\x1cftypavif\x00\x00\x00\x00", ""},
		{"bmp", "BM\x46\x00\x00\x00\x00\x00\x00\x00\x36\x00", ""},
		{"riff that is not webp", "RIFF\x10\x00\x00\x00WAVEfmt ", ""},
		{"svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`, ""},
		{"html", "<!DOCTYPE html><html></html>", ""},
		{"truncated png signature", "\x89PNG\r\n", ""},
		{"truncated webp header", "RIFF\x10\x00\x00\x00WEB", ""},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SniffImage([]byte(tc.data)); got != tc.want {
				t.Fatalf("SniffImage(%q) = %q, want %q", tc.data, got, tc.want)
			}
		})
	}
}
