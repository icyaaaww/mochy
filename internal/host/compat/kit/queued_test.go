package kit

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// The one old mapping of a queued message: a generated key has no
// submission id; pending carries only the client's id, delivered the
// four old tags.
func TestQueuedMessage(t *testing.T) {
	tests := []struct {
		name      string
		key       string
		delivered bool
		sub       string
		extra     map[string]any
	}{
		{"pending with id", "sub1", false, "sub1", map[string]any{extraSubmission: "sub1"}},
		{"pending generated", GeneratedKey + "ab", false, "", nil},
		{"delivered with id", "sub1", true, "sub1", map[string]any{extraInboxID: int64(4), extraInboxKind: "user_message",
			extraSubmission: "sub1", extraMessageUID: "inbox_4"}},
		{"delivered generated", GeneratedKey + "ab", true, "", map[string]any{extraInboxID: int64(4), extraInboxKind: "user_message",
			extraSubmission: "", extraMessageUID: "inbox_4"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SubmissionOf(tt.key); got != tt.sub {
				t.Fatalf("SubmissionOf = %q, want %q", got, tt.sub)
			}
			m := QueuedMessage(4, "user_message", tt.key, "hi", tt.delivered)
			if m.Role != "user" || m.Content != "hi" || !reflect.DeepEqual(m.Extra, tt.extra) {
				t.Fatalf("message %+v, want extra %v", m, tt.extra)
			}
		})
	}
}

func TestQueuedMessageWithFiles(t *testing.T) {
	sign := func(k string) (string, error) {
		if k == "u/o1/bad.png" {
			return "", errors.New("forbidden")
		}
		return "https://signed/" + k, nil
	}
	mixed := QueuedMessageWithFiles(5, "user_message", "sub1", "look",
		[]string{"image/png;u/o1/a.png", "image/webp;u/o1/bad.png"}, false, sign)
	if mixed.Content != "look" || len(mixed.UserInputMultiContent) != 3 {
		t.Fatalf("mixed = %+v", mixed)
	}
	if p := mixed.UserInputMultiContent[0]; p.Type != "text" || p.Text != "look" {
		t.Fatalf("text part = %+v", p)
	}
	raw, err := json.Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	if img := mixed.UserInputMultiContent[1].Image; img == nil || img.URL == nil || *img.URL != "https://signed/u/o1/a.png" ||
		img.MIMEType != "image/png" || !strings.Contains(string(raw), `"s3_key":"u/o1/a.png"`) {
		t.Fatalf("signed image = %+v, json = %s", img, raw)
	}
	if img := mixed.UserInputMultiContent[2].Image; img == nil || img.URL != nil ||
		img.MIMEType != "image/webp" || !strings.Contains(string(raw), `"s3_key":"u/o1/bad.png"`) {
		t.Fatalf("unsigned image = %+v, json = %s", img, raw)
	}

	imageOnly := QueuedMessageWithFiles(6, "user_message", "sub2", "",
		[]string{"image/png;u/o1/only.png"}, true, sign)
	if imageOnly.Content != "" || len(imageOnly.UserInputMultiContent) != 1 ||
		imageOnly.UserInputMultiContent[0].Type != "image_url" || imageOnly.Extra["_message_uid"] != "inbox_6" {
		t.Fatalf("image only = %+v", imageOnly)
	}
}

// A queued image whose store failed shows its base64, with no s3_key and
// nothing to sign, as the old history kept it.
func TestQueuedMessageWithInlineFile(t *testing.T) {
	signed := 0
	sign := func(k string) (string, error) { signed++; return "https://signed/" + k, nil }
	m := QueuedMessageWithFiles(7, "user_message", "sub3", "look",
		[]string{inboxdomain.InlineImage("image/png", "aGk="), "image/png;u/o1/a.png"}, false, sign)
	if len(m.UserInputMultiContent) != 3 {
		t.Fatalf("message = %+v", m)
	}
	img := m.UserInputMultiContent[1].Image
	if img == nil || img.URL != nil || img.Base64Data == nil || *img.Base64Data != "aGk=" || img.MIMEType != "image/png" {
		t.Fatalf("inline image = %+v", img)
	}
	//lint:ignore SA1019 the old wire shape carries s3_key in image.extra
	extra := img.Extra
	if extra != nil {
		t.Fatalf("inline image carries extra %v", extra)
	}
	if stored := m.UserInputMultiContent[2].Image; stored == nil || stored.URL == nil || *stored.URL != "https://signed/u/o1/a.png" || signed != 1 {
		t.Fatalf("stored image = %+v, signed %d", stored, signed)
	}
}
