package kit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// fakeImages stores by content: the key is the size and first byte. With
// err set, the failAt-th put (1-based) fails; 0 fails every put.
type fakeImages struct {
	puts   []string
	err    error
	failAt int
	calls  int
}

func (f *fakeImages) PutImage(_ context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error) {
	f.calls++
	if f.err != nil && (f.failAt == 0 || f.failAt == f.calls) {
		return "", f.err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("u/%s/images/uploaded/%d-%d", owner, len(data), data[0])
	f.puts = append(f.puts, mime+" "+key)
	return key, nil
}

func parse(role string, ps ...map[string]any) (*Content, error) {
	raw, err := json.Marshal(ps)
	if err != nil {
		return nil, err
	}
	return ParseMessage(InputMessage{Role: role, Content: raw}, "u1")
}

func bin(mime, data string) map[string]any {
	return map[string]any{"type": "binary", "mimeType": mime, "data": data}
}

func key(k, mime string) map[string]any {
	return map[string]any{"type": "s3_key", "s3Key": k, "mimeType": mime}
}

// Ports the limit half of TestParseRunAgentContent_ErrorCodes: each case's
// code and old text, in the old check order (parseRunAgentContent): an
// s3_key is checked for its owner, then MIME, then counted; a binary is
// counted, then its MIME and size; any role's images are checked.
func TestImageErrorCodes(t *testing.T) {
	big := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("a"), rundomain.MaxImageBytes+1))
	four := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("a"), 4<<20))
	hi := "aGVsbG8="
	png := bin("image/png", hi)
	cases := []struct {
		name, role, code, text string
		parts                  []map[string]any
	}{
		{"data empty", "user", "binary_data_empty", "binary content data is empty", []map[string]any{bin("image/png", "")}},
		{"mime required", "user", "binary_mime_required", "binary content mimeType is required", []map[string]any{bin("", hi)}},
		{"mime unsupported", "user", "binary_mime_unsupported", "unsupported image mimeType: image/svg+xml",
			[]map[string]any{bin("image/svg+xml", hi)}},
		{"invalid data url", "user", CodeInvalidContent, "invalid data url", []map[string]any{bin("", "data:image/png;base64")}},
		{"data url not base64", "user", CodeInvalidContent, "data url must be base64 encoded", []map[string]any{bin("", "data:image/png,abc")}},
		{"decode failed", "user", "binary_decode_failed", "", []map[string]any{bin("image/png", "%%%")}},
		{"part too large", "user", "binary_part_too_large", fmt.Sprintf("binary part too large: max %d bytes", rundomain.MaxImageBytes),
			[]map[string]any{bin("image/png", big)}},
		{"total too large", "user", "binary_total_too_large", fmt.Sprintf("total binary data too large: max %d bytes", rundomain.MaxImageTotalBytes),
			[]map[string]any{bin("image/png", four), bin("image/png", four), bin("image/png", four)}},
		{"too many", "user", "binary_part_too_many", "too many binary parts: max 4", []map[string]any{png, png, png, png, png}},
		{"too many before a bad fifth binary", "user", "binary_part_too_many", "", []map[string]any{png, png, png, png, bin("image/svg+xml", hi)}},
		{"s3_key mime", "user", "binary_mime_unsupported", "unsupported image mimeType: image/svg+xml",
			[]map[string]any{key("u/u1/images/uploaded/x.png", "image/svg+xml")}},
		{"fifth s3_key: mime before count", "user", "binary_mime_unsupported", "", []map[string]any{png, png, png, png, key("u/u1/a.svg", "image/svg+xml")}},
		{"foreign s3_key: owner before mime", "user", CodeForbidden, "invalid s3 key", []map[string]any{key("u/u2/a.svg", "image/svg+xml")}},
		{"assistant's image is checked", "assistant", "binary_mime_unsupported", "", []map[string]any{bin("image/svg+xml", hi)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parse(c.role, c.parts...)
			ie, ok := AsInput(err)
			if !ok || ie.Code != c.code || c.text != "" && ie.Msg != c.text {
				t.Fatalf("err = %v (%+v), want %s %q", err, ie, c.code, c.text)
			}
		})
	}
}

// Ports TestParseRunAgentContent_SuccessTextAndBinary/_S3KeySuccess/
// _SuccessDataURL: parts keep their order, a binary is stored and named by
// key under its (data URL) type, an s3_key keeps its key.
func TestContentMessage(t *testing.T) {
	f := &fakeImages{}
	c, err := parse("user", map[string]any{"type": "text", "text": "hello "}, bin("", "data:image/png;base64,aGVsbG8="),
		key("u/u1/images/uploaded/a.png", "IMAGE/PNG"), map[string]any{"type": "text", "text": "world"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Message(t.Context(), f, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if m.Content != "" || len(m.UserInputMultiContent) != 4 {
		t.Fatalf("message = %+v", m)
	}
	want := []string{"text hello ", "image_url image/png u/u1/images/uploaded/5-104",
		"image_url image/png u/u1/images/uploaded/a.png", "text world"}
	for i, p := range m.UserInputMultiContent {
		got := string(p.Type) + " " + p.Text
		if p.Image != nil {
			if p.Image.URL != nil {
				t.Fatalf("part %d has non-nil URL %q", i, *p.Image.URL)
			}
			key, ok := msg.InputBlobKey(p)
			if !ok {
				t.Fatalf("part %d missing blob key: %+v", i, p)
			}
			got = string(p.Type) + " " + p.Image.MIMEType + " " + key
		}
		if got != want[i] {
			t.Errorf("part %d = %q, want %q", i, got, want[i])
		}
	}
	if len(f.puts) != 1 || f.puts[0] != "image/png u/u1/images/uploaded/5-104" {
		t.Fatalf("stored %v", f.puts)
	}
}

// Without an image, or for another role, the message is the text alone and
// nothing is stored (old parseRunAgentMessage).
func TestContentMessageText(t *testing.T) {
	f := &fakeImages{}
	for _, role := range []string{"user", "assistant"} {
		parts := []map[string]any{{"type": "text", "text": "a"}}
		if role != "user" {
			parts = append(parts, bin("image/png", "aGk="))
		}
		c, err := parse(role, parts...)
		if err != nil {
			t.Fatal(err)
		}
		m, err := c.Message(t.Context(), f, "u1")
		if err != nil || string(m.Role) != role || m.Content != "a" || len(m.UserInputMultiContent) != 0 {
			t.Fatalf("%s: %+v, %v", role, m, err)
		}
		sent, err := c.Sent()
		if err != nil || !reflect.DeepEqual(sent, m) {
			t.Fatalf("%s: sent %+v, %v, want the message", role, sent, err)
		}
	}
	if len(f.puts) != 0 {
		t.Fatalf("stored %v", f.puts)
	}
}

// Sent is the message as the client sent it: each binary keeps its data
// and MIME as given, a data URL or unpadded base64 included, where Message
// stores it by key; text and s3_key parts are as Message has them.
func TestContentSent(t *testing.T) {
	c, err := parse("user", map[string]any{"type": "text", "text": "hello "}, bin("", "data:image/png;base64,aGVsbG8="),
		bin("image/png", "aGk"), key("u/u1/images/uploaded/a.png", "IMAGE/PNG"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Sent()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"text hello ", "image_url  data data:image/png;base64,aGVsbG8=", "image_url image/png data aGk",
		"image_url image/png key u/u1/images/uploaded/a.png"}
	if m.Content != "" || len(m.UserInputMultiContent) != len(want) {
		t.Fatalf("sent = %+v", m)
	}
	for i, p := range m.UserInputMultiContent {
		got := string(p.Type) + " " + p.Text
		switch {
		case p.Image != nil && p.Image.Base64Data != nil:
			got = string(p.Type) + " " + p.Image.MIMEType + " data " + *p.Image.Base64Data
		case p.Image != nil:
			key, ok := msg.InputBlobKey(p)
			if !ok || p.Image.URL != nil {
				t.Fatalf("part %d = %+v, want blob key with nil URL", i, p)
			}
			got = string(p.Type) + " " + p.Image.MIMEType + " key " + key
		}
		if got != want[i] {
			t.Errorf("part %d = %q, want %q", i, got, want[i])
		}
	}
}

// A store failure is not a 400: the image stays inline as base64, as old
// UploadForStorage kept it, and the rest of the message goes on.
func TestContentMessageStoreFails(t *testing.T) {
	boom := errors.New("disk full")
	c, err := parse("user", bin("image/png", "aGk="))
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Message(t.Context(), &fakeImages{err: boom}, "u1")
	if err != nil || len(m.UserInputMultiContent) != 1 {
		t.Fatalf("message = %+v, %v", m, err)
	}
	img := m.UserInputMultiContent[0].Image
	if img == nil || img.URL != nil || img.Base64Data == nil || *img.Base64Data != "aGk=" || img.MIMEType != "image/png" {
		t.Fatalf("image = %+v", img)
	}
}

// One of two images failing to store is not the request's failure: that
// image stays inline as base64, as old UploadForStorage kept it, the other
// is stored and named by its key, and the message goes on with both.
func TestOneImageStoreFailureKeepsBase64(t *testing.T) {
	boom := errors.New("disk full")
	f := &fakeImages{err: boom, failAt: 2}
	c, err := parse("user", bin("image/png", "aGk="), bin("image/png", "aGVsbG8="))
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Message(t.Context(), f, "u1")
	if err != nil || len(m.UserInputMultiContent) != 2 {
		t.Fatalf("message = %+v, %v", m, err)
	}
	storedPart := m.UserInputMultiContent[0]
	stored := storedPart.Image
	storedKey, ok := msg.InputBlobKey(storedPart)
	if stored == nil || stored.URL != nil || !ok || storedKey != "u/u1/images/uploaded/2-104" ||
		stored.Base64Data != nil || stored.MIMEType != "image/png" {
		t.Fatalf("first image = %+v, want the stored key", storedPart)
	}
	inline := m.UserInputMultiContent[1].Image
	if inline == nil || inline.URL != nil || inline.Base64Data == nil || *inline.Base64Data != "aGVsbG8=" ||
		inline.MIMEType != "image/png" {
		t.Fatalf("second image = %+v, want inline base64", inline)
	}
	if len(f.puts) != 1 || f.puts[0] != "image/png u/u1/images/uploaded/2-104" {
		t.Fatalf("stored %v", f.puts)
	}
}
