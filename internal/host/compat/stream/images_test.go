package stream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/runevent"
)

// A model image shows as the old image_content {messageId, mime_type,
// url} with a signed URL (chat row 48); one that cannot be signed is not
// sent; tool_result_metadata's images are signed too. Without a signer
// the events pass unchanged.
func TestImagesSigned(t *testing.T) {
	img := func(key string) map[string]string {
		return map[string]string{"messageId": "n1", "mime_type": "image/png", "url": msg.BlobURL(key)}
	}
	meta := map[string]any{"tool_call_id": "tc1", "images": []map[string]string{{"mime_type": "image/png", "url": msg.BlobURL("k/read")}}}
	l := newLog(t).genStart(1, 0).openRound(1, "").
		custom(runevent.ImageContentName, img("k/a")).
		custom(runevent.ImageContentName, img("k/bad")).
		custom(runevent.ToolResultMetadataName, meta).
		seal(completed)
	s := started
	s.Sign = func(_ context.Context, key string) (string, error) {
		if key == "k/bad" {
			return "", errors.New("cannot sign")
		}
		return "/api/blob/" + key + "?sig=x", nil
	}
	rec := httptest.NewRecorder()
	Serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil), s, Fresh(), (&follower{l: l}).follow)
	fs := parse(t, rec.Body.String())
	if got := types(fs); got != "RUN_STARTED image_content#2 tool_result_metadata#4 RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
	v, _ := fs[1].ev["value"].(map[string]any)
	if len(v) != 3 || v["messageId"] != "n1" || v["mime_type"] != "image/png" || v["url"] != "/api/blob/k/a?sig=x" {
		t.Fatalf("image_content = %v", v)
	}
	m, _ := fs[2].ev["value"].(map[string]any)
	images, _ := m["images"].([]any)
	if len(images) != 1 || images[0].(map[string]any)["url"] != "/api/blob/k/read?sig=x" || m["tool_call_id"] != "tc1" {
		t.Fatalf("tool_result_metadata = %v", m)
	}

	fs, _ = serve(t, Fresh(), &follower{l: l})
	if v, _ := fs[1].ev["value"].(map[string]any); v["url"] != msg.BlobURL("k/a") {
		t.Fatalf("unsigned image_content = %v", v)
	}
}
