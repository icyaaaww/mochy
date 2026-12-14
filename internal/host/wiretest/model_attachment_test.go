package wiretest

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestWiredModelAttachmentURLSurvivesReplay(t *testing.T) {
	t.Parallel()
	matrix.One(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		const base = "https://attachments.example"
		up := fakeoai.New(t, fakeoai.Text("blue"), fakeoai.Text("a square"))
		s := startNative(t, db, wire.Options{
			Deploy: upDeploy(up), BaseURL: base, ModelAttachmentKey: kernel.NewSecret(strings.Repeat("a", 32)),
		})
		png, err := base64.StdEncoding.DecodeString(tinyPNGBase64(t))
		if err != nil {
			t.Fatal(err)
		}
		var pre struct {
			UploadURL string            `json:"upload_url"`
			Key       string            `json:"s3_key"`
			Headers   map[string]string `json:"headers"`
		}
		s.call(http.MethodPost, "/api/files/presign-upload", map[string]string{
			"filename": "square.png", "content_type": "image/png", "path": "images/uploaded",
		}, http.StatusOK, &pre)
		put := httptest.NewRequest(http.MethodPut, pre.UploadURL, bytes.NewReader(png))
		for k, v := range pre.Headers {
			put.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, put)
		if rec.Code/100 != 2 {
			t.Fatalf("upload = %d %s", rec.Code, rec.Body)
		}

		turn := func(path, text string, extra ...map[string]string) (branch, link string) {
			t.Helper()
			want := len(up.ChatRequests()) + 1
			parts := append([]map[string]string{{"t": "text", "text": text}}, extra...)
			var a nativeAdmission
			s.call(http.MethodPost, path, map[string]any{
				"key": text, "agent": map[string]any{"chat": true}, "message": map[string]any{"parts": parts},
			}, http.StatusAccepted, &a)
			es := s.openStream(a).toEnd()
			if end := es[len(es)-1]; end.Type != "RUN_FINISHED" {
				t.Fatalf("%q ended with %s", text, end.Raw)
			}
			calls := upRequests(t, up)
			if len(calls) != want || !calls[want-1].has(text) {
				t.Fatalf("expected one new upstream call for %q, got %d total", text, len(calls))
			}
			return a.Branch, singleUserImageURL(t, calls[want-1])
		}
		branch, firstURL := turn("/api/trees", "what color?", map[string]string{
			"t": "image", "key": pre.Key, "mime": "image/png",
		})
		if !strings.HasPrefix(firstURL, base+"/api/signed/model-attachment?") {
			t.Fatal("model did not receive a stable attachment URL")
		}
		// This mux is mounted without stripping /api. Check the actual model
		// route: neither a login credential nor a malformed grant authorizes it.
		path, _, _ := strings.Cut(firstURL, "?")
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, invalid := range []struct{ target, bearer string }{
				{path, ""}, {path, token}, {path + "?token=" + token, ""}, {firstURL + "x", ""},
			} {
				if denied := doAPI(s.h, method, invalid.target, invalid.bearer, ""); denied.Code != http.StatusNotFound {
					t.Fatalf("%s without a valid attachment grant = %d", method, denied.Code)
				}
			}
		}
		// Serve the exact upstream URL in process, without an owner login.
		got := doAPI(s.h, http.MethodGet, firstURL, "", "")
		if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), png) {
			t.Fatalf("model GET = %d (%d bytes), want uploaded PNG", got.Code, got.Body.Len())
		}

		// A text-only follow-up replays the image before the client has
		// ever requested a display preview.
		_, replayURL := turn("/api/branches/"+branch+"/messages", "what shape?")
		if replayURL != firstURL {
			t.Fatal("replay changed the model attachment URL")
		}

		var history struct {
			Messages []struct {
				Node struct {
					ID    string
					Parts []struct{ T, Key, Ref, URL string }
				}
			}
		}
		s.call(http.MethodGet, "/api/branches/"+branch+"/messages", nil, http.StatusOK, &history)
		if len(history.Messages) == 0 || len(history.Messages[0].Node.Parts) != 2 {
			t.Fatal("missing first user image in history")
		}
		n := history.Messages[0].Node
		if p := n.Parts[1]; p.T != "image" || p.Key != pre.Key || p.Ref != "attachment:/"+n.ID+"/0" || p.URL == firstURL {
			t.Fatal("history must retain the image key and attachment ref separately from the model URL")
		}
	})
}

func singleUserImageURL(t *testing.T, c upCall) string {
	t.Helper()
	var urls []string
	for _, m := range c.Messages {
		if m.Role != "user" {
			continue
		}
		parts, _ := m.Content.([]any)
		for _, item := range parts {
			part, _ := item.(map[string]any)
			if part["type"] == "image_url" {
				image, _ := part["image_url"].(map[string]any)
				link, _ := image["url"].(string)
				urls = append(urls, link)
			}
		}
	}
	if len(urls) != 1 {
		t.Fatalf("upstream user images = %d, want 1", len(urls))
	}
	return urls[0]
}
