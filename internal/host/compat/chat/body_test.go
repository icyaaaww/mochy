package chat

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/kernel"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// The old image contract accepts 10 MiB before base64 and JSON overhead.
func TestChatBodyAtOldImageMaximumIsAdmitted(t *testing.T) {
	w := newWorld(t)
	w.admitErr = rundomain.ErrSlotBusy
	images := &countingImages{}
	w.images = images
	data := base64.StdEncoding.EncodeToString(make([]byte, 5<<20))
	rec := w.do(http.MethodPost, "/v1/chat", map[string]any{"sessionId": "b1", "messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "binary", "mimeType": "image/png", "data": data}, map[string]any{"type": "binary", "mimeType": "image/png", "data": data}}}}})
	if rec.Code != http.StatusOK || len(w.admitted) != 1 {
		t.Fatalf("image maximum = %d %s, admissions %d", rec.Code, rec.Body.String(), len(w.admitted))
	}
	if images.calls != 2 || images.bytes != 10<<20 {
		t.Fatalf("stored %d images, %d bytes", images.calls, images.bytes)
	}
}

type countingImages struct {
	calls int
	bytes int64
}

func (s *countingImages) PutImage(_ context.Context, owner kernel.OwnerID, _ string, r io.Reader) (string, error) {
	n, err := io.Copy(io.Discard, r)
	s.bytes += n
	s.calls++
	return fmt.Sprintf("u/%s/images/%d.png", owner, s.calls), err
}

func (*countingImages) Sign(context.Context, kernel.OwnerID, string) (filesapp.Signed, error) {
	return filesapp.Signed{}, nil
}

// The old switch-channel route read at most 4 KiB; the size is written out so
// that a changed bound fails here.
func TestSwitchBodyLimit(t *testing.T) {
	const limit = 4 << 10
	prefix, suffix := `{"provider_id":"`, `"}`
	for _, size := range []int{limit, limit + 1} {
		w := newWorld(t)
		body := prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
		rec := w.do(http.MethodPost, "/v1/sessions/b1/switch-channel", body)
		want := http.StatusNotFound
		if size > limit {
			want = http.StatusBadRequest
		}
		if rec.Code != want {
			t.Fatalf("body %d = %d %s, want %d", size, rec.Code, rec.Body.String(), want)
		}
	}
}
