package kit

import (
	"testing"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// One image MIME rule, files/domain's, compat keeping no copy: an upload, a chat
// binary, a chat s3_key and run admission agree on every type, and the
// message names the bare type.
func TestImageMIMEOneRule(t *testing.T) {
	for _, mime := range []string{"image/png", " IMAGE/PNG ", "image/png; charset=binary", "image/svg+xml", "text/plain"} {
		bare, want := filesdomain.ImageMediaType(mime)
		_, binErr := parse("user", bin(mime, "aGk="))
		_, keyErr := parse("user", key("u/u1/images/uploaded/a.png", mime))
		_, runErr := rundomain.CheckImages([]rundomain.ImageInput{{Source: rundomain.ImageKey, Key: "k", MIME: mime}})
		_, runBinErr := rundomain.CheckImages([]rundomain.ImageInput{{Source: rundomain.ImageBinary, Data: "aGk=", MIME: mime}})
		for name, err := range map[string]error{"binary": binErr, "s3_key": keyErr, "run key": runErr, "run binary": runBinErr} {
			if (err == nil) != want {
				t.Errorf("%q: files says %v, %s says %v", mime, want, name, err)
			}
		}
		if !want {
			continue
		}
		f := &fakeImages{}
		c, err := parse("user", bin(mime, "aGk="), key("u/u1/images/uploaded/a.png", mime))
		if err != nil {
			t.Fatal(err)
		}
		m, err := c.Message(t.Context(), f, "u1")
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range m.UserInputMultiContent {
			if p.Image.MIMEType != bare {
				t.Errorf("%q: part %d names %q, want %q", mime, i, p.Image.MIMEType, bare)
			}
		}
	}
}

// Text parts join as run joins them, with an image or without:
// the stored text of [a, b] is the same either way.
func TestTextPartsJoinAsRun(t *testing.T) {
	text := map[string]any{"type": "text", "text": "a"}
	text2 := map[string]any{"type": "text", "text": "b"}
	c, err := parse("user", text, text2)
	if err != nil {
		t.Fatal(err)
	}
	if want := rundomain.JoinText([]string{"a", "b"}); c.Text != want {
		t.Fatalf("text %q, want %q", c.Text, want)
	}
}
