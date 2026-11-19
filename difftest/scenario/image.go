package scenario

import (
	"encoding/base64"
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// pngBase64 is a 1x1 PNG.
const pngBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func onePNG() []byte {
	b, _ := base64.StdEncoding.DecodeString(pngBase64)
	return b
}

// imageChat is a chat-mode body whose user message is text plus parts, in
// the shape of fe useChat.ts:1545-1550.
func imageChat(run, text string, parts ...any) map[string]any {
	content := append([]any{map[string]any{"type": "text", "text": text}}, parts...)
	return map[string]any{"runId": run, "messages": []any{map[string]any{"role": "user", "content": content}},
		"forwardedProps": map[string]any{"model": Model, "mode": "chat"}}
}

func s3Part(key, mime string) map[string]any {
	return map[string]any{"type": "s3_key", "s3Key": key, "mimeType": mime}
}

// ImageMessage is S15: an uploaded image sent by key reaches the model as
// a data URL (a file store has no public URL), an inline image is stored
// by key, the history shows both, and too many parts, an unsupported type
// and a key outside the caller's space are refused.
func ImageMessage() Scenario {
	inline := map[string]any{"type": "binary", "mimeType": "image/png", "data": pngBase64}
	img := s3Part("{{key}}", "image/png")
	return Scenario{
		Name: "s15-image-message",
		Assets: []string{"code:chat#41", "code:chat#43", "commits-2#90", "memory-1#96", "code:platform#61",
			"03-business-tests-chat row 27", "03-business-tests-chat row 48", "03-business-tests-chat row 56",
			"03-business-tests-platform row 11", "03-business-tests-platform row 20"},
		Upstream: map[string][]fakeup.Reply{
			"img": append([]fakeup.Reply{text("a single pixel"), text("the same pixel")}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", Blob: true},
			HTTP{Name: "upload", Proc: "A", Method: http.MethodPost, Path: "/v1/files/upload-to-s3",
				Multipart: &Multipart{Field: "file", Filename: "pixel.png", ContentType: "image/png", Bytes: onePNG()},
				Save:      map[string]string{"key": "s3_key"}},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: imageChat("run-s15", "what is this "+fakeup.Marker("img"), img)},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			OpenSSE{Stream: "inline", Proc: "A", Path: "/v1/chat",
				Body: inSession(imageChat("run-s15-inline", "and this "+fakeup.Marker("img"), inline))},
			WaitStreamEnd{Stream: "inline", Timeout: 30 * sec},
			get("history", "A", "/v1/sessions/{{session}}"),
			OpenSSE{Stream: "five", Proc: "A", Path: "/v1/chat",
				Body: imageChat("run-s15-five", "five "+fakeup.Marker("img"), img, img, img, img, img)},
			WaitStreamEnd{Stream: "five", Timeout: 30 * sec},
			OpenSSE{Stream: "svg", Proc: "A", Path: "/v1/chat",
				Body: imageChat("run-s15-svg", "svg "+fakeup.Marker("img"), s3Part("{{key}}", "image/svg+xml"))},
			WaitStreamEnd{Stream: "svg", Timeout: 30 * sec},
			OpenSSE{Stream: "escape", Proc: "A", Path: "/v1/chat",
				Body: imageChat("run-s15-escape", "escape "+fakeup.Marker("img"), s3Part("../../etc/passwd", "image/png"))},
			WaitStreamEnd{Stream: "escape", Timeout: 30 * sec},
		},
	}
}
