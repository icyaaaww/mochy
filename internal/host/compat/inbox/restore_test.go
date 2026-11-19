package inbox

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// Ports old internal/api/chat.go:1556-1577 queueMessage: the inbox parses
// its message with the chat parser (parseRunAgentMessage), so an s3_key
// image queues like text, role is the old lenient rule, text parts join
// as run joins them (the old parser used no separator), and every
// parse refusal is a 400 {error} without a
// code. Old biz/inbox.go:157-168 Validate refuses a long submission id and
// a message with neither text nor image.
func TestQueueParsesLikeChat(t *testing.T) {
	img := `{"type":"s3_key","s3Key":"u/o1/images/uploaded/a.png","mimeType":"image/png"}`
	for _, tc := range []struct {
		name, body, code, text string
		status                 int
		image                  bool
	}{
		{name: "s3_key image", body: `{"role":"user","content":[{"type":"text","text":"see"},` + img + `]}`, status: 201, text: "see", image: true},
		{name: "image only", body: `{"role":"user","content":[` + img + `]}`, status: 201, image: true},
		{name: "binary image", body: `{"role":"user","content":[{"type":"binary","mimeType":"image/png","data":"aGk="}]}`, status: 201, image: true},
		{name: "role missing", body: `{"content":[{"type":"text","text":"a"}]}`, status: 201, text: "a"},
		{name: "role User", body: `{"role":" User","content":[{"type":"text","text":"a"}]}`, status: 201, text: "a"},
		{name: "parts join", body: `{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}`, status: 201, text: "a\n\nb"},
		{name: "string content", body: `{"role":"user","content":"also B"}`, status: 400},
		{name: "assistant role", body: `{"role":"assistant","content":[{"type":"text","text":"x"}]}`, status: 400},
		{name: "foreign key", body: `{"role":"user","content":[{"type":"s3_key","s3Key":"u/o2/a.png","mimeType":"image/png"}]}`, status: 400},
		{name: "blank text", body: `{"role":"user","content":[{"type":"text","text":"  "}]}`, status: 400, code: "INVALID_INBOX_ITEM"},
		{name: "long submission id", body: `{"role":"user","submission_id":"` + strings.Repeat("s", 201) + `","content":[{"type":"text","text":"a"}]}`,
			status: 400, code: "INVALID_INBOX_ITEM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			rec := f.serve(t, http.MethodPost, "/v1/sessions/b1/inbox", tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			resp := decode(t, rec.Body.String())
			if tc.status != 201 {
				want := any(nil)
				if tc.code != "" {
					want = tc.code
				}
				if resp["code"] != want || len(f.sent) != 0 {
					t.Fatalf("body %v sent %d, want code %q", resp, len(f.sent), tc.code)
				}
				return
			}
			m := f.sent[0].Message
			if m.Role != "user" || m.Content != tc.text && len(m.UserInputMultiContent) == 0 || (len(m.UserInputMultiContent) > 0) != tc.image {
				t.Fatalf("sent %+v", m)
			}
		})
	}
}

// Ports old internal/service/inbox.go:207-227 WithdrawQueuedMessage and its
// test "withdraw delivered" (inbox_test.go:1163-1166): withdrawing a
// delivered item is no error; it answers 200 with the item as it is now.
// A binary image is stored and queued by its key.
func TestWithdrawDelivered(t *testing.T) {
	f := newFake()
	f.items = append(f.items, item(t, 7, inboxdomain.Turn, "k7", "draft"))
	if err := f.items[0].Claim("r1", inboxdomain.Admission); err != nil {
		t.Fatal(err)
	}
	rec := f.serve(t, http.MethodDelete, "/v1/sessions/b1/inbox/7", "")
	resp := decode(t, rec.Body.String())
	if rec.Code != 200 || resp["status"] != "delivered" || resp["message_id"] != "inbox_7" || resp["id"] != 7.0 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// Queued turns with images (image-only and mixed text+image) preserve their
// text and signed image parts across POST, GET, PATCH and DELETE responses.
func TestQueuedImageResponses(t *testing.T) {
	imgPart := `{"type":"s3_key","s3Key":"u/o1/images/uploaded/a.png","mimeType":"image/png"}`
	wantImg := map[string]any{
		"type": "image_url",
		"image": map[string]any{
			"url":       "https://signed/o1/u/o1/images/uploaded/a.png",
			"mime_type": "image/png",
			"extra":     map[string]any{"s3_key": "u/o1/images/uploaded/a.png"},
		},
	}

	t.Run("image only across POST GET PATCH DELETE", func(t *testing.T) {
		f := newFake()
		rec := f.serve(t, http.MethodPost, "/v1/sessions/b1/inbox",
			`{"role":"user","submission_id":"img1","content":[`+imgPart+`]}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST status %d: %s", rec.Code, rec.Body.String())
		}
		wantMsg := map[string]any{
			"role":                     "user",
			"content":                  "",
			"user_input_multi_content": []any{wantImg},
			"extra":                    map[string]any{"_inbox_submission_id": "img1"},
		}
		if got := decode(t, rec.Body.String())["message"]; !reflect.DeepEqual(got, wantMsg) {
			t.Fatalf("POST message = %v, want %v", got, wantMsg)
		}

		rec = f.serve(t, http.MethodGet, "/v1/sessions/b1/inbox", "")
		var list struct{ Items []map[string]any }
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 ||
			!reflect.DeepEqual(list.Items[0]["message"], wantMsg) {
			t.Fatalf("GET = %d %s, want %v", rec.Code, rec.Body.String(), wantMsg)
		}

		rec = f.serve(t, http.MethodPatch, "/v1/sessions/b1/inbox/42", `{"deliver":"run_end"}`)
		if rec.Code != http.StatusOK || !reflect.DeepEqual(decode(t, rec.Body.String())["message"], wantMsg) {
			t.Fatalf("PATCH = %d %s, want %v", rec.Code, rec.Body.String(), wantMsg)
		}

		rec = f.serve(t, http.MethodDelete, "/v1/sessions/b1/inbox/42", "")
		if rec.Code != http.StatusOK || !reflect.DeepEqual(decode(t, rec.Body.String())["message"], wantMsg) {
			t.Fatalf("DELETE = %d %s, want %v", rec.Code, rec.Body.String(), wantMsg)
		}
	})

	t.Run("mixed text and image with unsignable fallback", func(t *testing.T) {
		f := newFake()
		f.unsignable = map[string]bool{"u/o1/images/uploaded/bad.png": true}
		badPart := `{"type":"s3_key","s3Key":"u/o1/images/uploaded/bad.png","mimeType":"image/png"}`
		rec := f.serve(t, http.MethodPost, "/v1/sessions/b1/inbox",
			`{"role":"user","content":[{"type":"text","text":"look"},`+imgPart+`,`+badPart+`]}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST status %d: %s", rec.Code, rec.Body.String())
		}
		wantMixed := map[string]any{
			"role":    "user",
			"content": "look",
			"user_input_multi_content": []any{
				map[string]any{"type": "text", "text": "look"},
				wantImg,
				map[string]any{
					"type": "image_url",
					"image": map[string]any{
						"mime_type": "image/png",
						"extra":     map[string]any{"s3_key": "u/o1/images/uploaded/bad.png"},
					},
				},
			},
		}
		if got := decode(t, rec.Body.String())["message"]; !reflect.DeepEqual(got, wantMixed) {
			t.Fatalf("POST mixed message = %v, want %v", got, wantMixed)
		}
	})
}
