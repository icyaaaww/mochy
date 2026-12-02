package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
)

// signingImages signs every key to url, or fails when url is empty.
type signingImages struct{ url string }

func (signingImages) PutImage(context.Context, kernel.OwnerID, string, io.Reader) (string, error) {
	return "", errors.New("not stored here")
}

func (s signingImages) Sign(context.Context, kernel.OwnerID, string) (filesapp.Signed, error) {
	if s.url == "" {
		return filesapp.Signed{}, errors.New("cannot sign")
	}
	return filesapp.Signed{URL: s.url}, nil
}

// A queued receipt shows each stored image the old way: its key in
// extra.s3_key and, when it signs, a signed url; one that does not sign
// keeps the key alone. An inline image keeps its bytes, and the server's
// internal reference never shows.
func TestReceiptShowsStoredImagesTheOldWay(t *testing.T) {
	m, err := msg.UserInput(wire.Parts{wire.Text{Text: "look"},
		wire.Image{Key: "u/u1/images/a.png", Mime: "image/png"}, wire.Image{Mime: "image/png", Data: "QUJD"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, url string
	}{{"signed", "https://signed/a"}, {"localfs", "/api/blob/u/u1/images/a.png?sig=1"}, {"unsigned", ""}} {
		d := &deps{images: signingImages{url: c.url}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		out := d.shownImages(t.Context(), "u1", m)
		stored, inline := out.UserInputMultiContent[1].Image, out.UserInputMultiContent[2].Image
		//lint:ignore SA1019 the old wire shape carries s3_key in image.extra
		extra := stored.Extra
		if extra["s3_key"] != "u/u1/images/a.png" {
			t.Errorf("%s: stored image extra = %v, want its key", c.name, extra)
		}
		if _, leaked := msg.InputBlobKey(out.UserInputMultiContent[1]); leaked {
			t.Errorf("%s: receipt kept internal blob key on part Extra: %v", c.name, out.UserInputMultiContent[1].Extra)
		}
		if got := stored.URL; c.url == "" && got != nil || c.url != "" && (got == nil || *got != c.url) {
			t.Errorf("%s: stored image url = %v, want %q", c.name, got, c.url)
		}
		if inline.Base64Data == nil || *inline.Base64Data != "QUJD" {
			t.Errorf("%s: inline image = %+v, want its bytes", c.name, inline)
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatalf("%s: marshal receipt: %v", c.name, err)
		}
		if strings.Contains(string(b), msg.BlobKeyExtra) {
			t.Errorf("%s: receipt message %s shows the internal blob key", c.name, b)
		}
	}
	if k, ok := msg.InputBlobKey(m.UserInputMultiContent[1]); !ok || k != "u/u1/images/a.png" || m.UserInputMultiContent[1].Image.URL != nil {
		t.Fatalf("the message itself was changed: %+v", m.UserInputMultiContent[1])
	}
}

// When the queue no longer holds the turn, the receipt falls back to the
// request's message, shown the same old way.
func TestQueuedReceiptFallbackShowsTheKey(t *testing.T) {
	w := newWorld(t)
	w.draining = true
	w.images = &countingImages{}
	w.admitOut = runapp.AdmitOutput{Tree: "t1", Branch: "b1", Item: "it_1", Queued: true}
	rec := w.do(http.MethodPost, "/v1/chat", map[string]any{
		"runId": "run-fallback", "sessionId": "b1",
		"messages": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "look"},
			map[string]any{"type": "binary", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString([]byte("png"))},
		}}},
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), msg.BlobKeyExtra) {
		t.Fatalf("receipt %s shows the internal blob key", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"s3_key":"u/u1/images/1.png"`) {
		t.Fatalf("receipt %s does not name the stored image by its key", rec.Body.String())
	}
}
