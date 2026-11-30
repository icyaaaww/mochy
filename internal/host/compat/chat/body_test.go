package chat

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	runapp "github.com/mochyai/mochy/internal/run/app"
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
	// fails is how many stores fail before the first succeeds.
	fails int
	// failOn, when non-nil, overrides fails for the 1-based call count.
	failOn func(call int) bool
}

func (s *countingImages) PutImage(_ context.Context, owner kernel.OwnerID, _ string, r io.Reader) (string, error) {
	n, err := io.Copy(io.Discard, r)
	s.bytes += n
	s.calls++
	shouldFail := s.calls <= s.fails
	if s.failOn != nil {
		shouldFail = s.failOn(s.calls)
	}
	if shouldFail {
		return "", errors.New("store unavailable")
	}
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

// A chat body's inline image is handed to admission as the client sent it
// beside the stored form under the same runId, and a replayed 202 queued
// receipt reflects the persisted inbox item rather than the retry's image form.
func TestChatImageRetryAdmitsTheSameSentMessage(t *testing.T) {
	pngB64 := base64.StdEncoding.EncodeToString([]byte("png"))
	for _, tc := range []struct {
		name     string
		failOn   func(int) bool
		wantBlob bool
	}{
		{"put fails then succeeds", func(call int) bool { return call == 1 }, false},
		{"put succeeds then fails", func(call int) bool { return call == 2 }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.draining = true
			w.images = &countingImages{failOn: tc.failOn}
			w.admitOut = runapp.AdmitOutput{Tree: "t1", Branch: "b1", Item: "it_1", Queued: true}
			w.onAdmit = func(in any) {
				si, ok := in.(runapp.SendInput)
				if !ok {
					return
				}
				// Persist only on the first admission for this key; retries replay it.
				for _, existing := range w.items {
					if string(existing.Key()) == string(si.Key) {
						return
					}
				}
				var files []string
				var text string
				for _, p := range si.Message.UserInputMultiContent {
					switch {
					case p.Type == "text":
						text = p.Text
					case p.Image != nil && p.Image.Base64Data != nil:
						files = append(files, inboxdomain.InlineImage(p.Image.MIMEType, *p.Image.Base64Data))
					case p.Image != nil && p.Image.URL != nil:
						key, _ := msg.BlobKey(*p.Image.URL)
						files = append(files, p.Image.MIMEType+";"+key)
					}
				}
				it, err := inboxdomain.RestoreItem(inboxdomain.ItemSnapshot{
					ID: "it_1", Owner: owner, Branch: si.Branch, Kind: inboxdomain.Turn, Mode: inboxdomain.NextCall,
					Content: inboxdomain.Content{Text: text, Files: files}, Key: inboxdomain.IdempotencyKey(si.Key),
					Seq: 9, State: inboxdomain.StatePending,
				})
				if err != nil {
					t.Fatal(err)
				}
				w.items = append(w.items, it)
			}

			body := map[string]any{
				"runId": "run-img-replay", "sessionId": "b1",
				"messages": []any{map[string]any{"role": "user", "content": []any{
					map[string]any{"type": "text", "text": "look"},
					map[string]any{"type": "binary", "mimeType": "image/png", "data": pngB64},
				}}},
			}
			rec1 := w.do(http.MethodPost, "/v1/chat", body)
			rec2 := w.do(http.MethodPost, "/v1/chat", body)
			if rec1.Code != http.StatusAccepted || rec2.Code != http.StatusAccepted {
				t.Fatalf("statuses = %d, %d; want 202, 202 (%s / %s)", rec1.Code, rec2.Code, rec1.Body.String(), rec2.Body.String())
			}
			if len(w.admitted) != 2 {
				t.Fatalf("admissions = %d, want 2", len(w.admitted))
			}
			first, second := w.admitted[0].(runapp.SendInput), w.admitted[1].(runapp.SendInput)
			if first.Key != "run-img-replay" || second.Key != "run-img-replay" {
				t.Fatalf("keys = %q, %q; want fixed runId", first.Key, second.Key)
			}
			if first.Sent == nil || !reflect.DeepEqual(first.Sent, second.Sent) {
				t.Fatalf("sent forms differ:\n%#v\n%#v", first.Sent, second.Sent)
			}
			if reflect.DeepEqual(first.Message, second.Message) {
				t.Fatalf("stored forms should differ (inline vs stored): %#v", first.Message)
			}
			b1, b2 := jsonBody(t, rec1), jsonBody(t, rec2)
			if !reflect.DeepEqual(b1, b2) {
				t.Fatalf("202 replay receipt differs from persisted item:\nfirst:  %#v\nsecond: %#v", b1, b2)
			}
			msgMap := b2["message"].(map[string]any)
			parts := msgMap["user_input_multi_content"].([]any)
			img := parts[1].(map[string]any)["image"].(map[string]any)
			if tc.wantBlob {
				// The old shape: the key in extra.s3_key, never the server's
				// internal reference (this fake signs no URL).
				extra, _ := img["extra"].(map[string]any)
				if extra["s3_key"] != "u/u1/images/1.png" || img["url"] != nil || img["base64data"] != nil {
					t.Fatalf("replayed image = %#v, want the persisted key in extra.s3_key", img)
				}
			} else {
				if d, _ := img["base64data"].(string); d != pngB64 || img["url"] != nil {
					t.Fatalf("replayed image = %#v, want persisted inline base64", img)
				}
			}
		})
	}
}

// Plain text and s3_key-only chat messages skip constructing a separate Sent
// message because decode never rewrites their parts.
func TestChatSkipsSentWithoutBinaryImages(t *testing.T) {
	w := newWorld(t)
	w.admitErr = rundomain.ErrSlotBusy
	w.do(http.MethodPost, "/v1/chat", send("hello"))
	w.do(http.MethodPost, "/v1/chat", map[string]any{
		"runId": "run-s3", "sessionId": "b1",
		"messages": []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "look"},
			map[string]any{"type": "s3_key", "s3Key": "u/u1/images/existing.png", "mimeType": "image/png"},
		}}},
	})
	if len(w.admitted) != 2 {
		t.Fatalf("admissions = %d, want 2", len(w.admitted))
	}
	for i, raw := range w.admitted {
		si := raw.(runapp.SendInput)
		if si.Sent != nil {
			t.Fatalf("admission %d set Sent = %#v, want nil without inline binary images", i, si.Sent)
		}
		if si.Message == nil {
			t.Fatalf("admission %d has nil Message", i)
		}
	}
}
