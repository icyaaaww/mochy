package sessions

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
)

func TestHistoryImageSourceRefDisplayAndGeneratedImagesUsage(t *testing.T) {
	w := newWorld(t)
	disp := json.RawMessage(`{"image_gen":{"model":"img-a","prompt":"fox","revised_prompt":"arctic fox"}}`)
	assistant := wire.Node{
		ID:      "n_asst",
		Role:    wire.RoleAssistant,
		Display: disp,
		Usage:   &wire.TokenUsage{GeneratedImages: 2},
		Parts: wire.Parts{
			wire.Image{Key: "u/u1/out0.png", Mime: "image/png"},
			wire.Image{Key: "u/u1/out1.png", Mime: "image/png"},
		},
	}
	toolInspect := wire.Node{
		ID:   "n_tool",
		Role: wire.RoleTool,
		Parts: wire.Parts{
			wire.ToolResult{CallID: "tc1", Name: "inspect_image", Content: "Inspected attachment:/n_asst/0", Status: wire.ToolOK},
			wire.Image{Key: "u/u1/resized.jpg", Mime: "image/jpeg", SourceRef: resourceuri.AttachmentRef{Node: "n_asst", Index: 0}},
		},
	}
	w.history = convdomain.History{Rows: []convdomain.Row{
		{No: 1, Branch: "b1", At: at, Node: assistant},
		{No: 2, ParentNo: 1, Branch: "b1", At: at, Node: toolInspect},
	}}

	var raw struct {
		Messages []struct {
			Extra        map[string]json.RawMessage `json:"extra"`
			ResponseMeta *struct {
				Usage struct {
					GeneratedImages int `json:"generated_images"`
				} `json:"usage"`
			} `json:"response_meta"`
			In  []json.RawMessage `json:"user_input_multi_content"`
			Out []json.RawMessage `json:"assistant_output_multi_content"`
		} `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 2 {
		t.Fatalf("GET = %d %+v", code, raw)
	}

	// Assistant node carries generated_images usage, _display.image_gen, and canonical refs.
	m0 := raw.Messages[0]
	if m0.ResponseMeta == nil || m0.ResponseMeta.Usage.GeneratedImages != 2 {
		t.Fatalf("assistant usage = %+v, want generated_images=2", m0.ResponseMeta)
	}
	if string(m0.Extra["_display"]) != string(disp) {
		t.Fatalf("assistant _display = %s, want %s", m0.Extra["_display"], disp)
	}
	wantOut0 := `{"type":"image_url","image":{"url":"https://signed/u1/u/u1/out0.png","mime_type":"image/png","extra":{"ref":"attachment:/n_asst/0","s3_key":"u/u1/out0.png"}}}`
	wantOut1 := `{"type":"image_url","image":{"url":"https://signed/u1/u/u1/out1.png","mime_type":"image/png","extra":{"ref":"attachment:/n_asst/1","s3_key":"u/u1/out1.png"}}}`
	if len(m0.Out) != 2 || string(m0.Out[0]) != wantOut0 || string(m0.Out[1]) != wantOut1 {
		t.Fatalf("assistant images = %s", m0.Out)
	}

	// inspect_image tool node preserves source_ref alongside ref and s3_key.
	m1 := raw.Messages[1]
	wantToolImg := `{"type":"image_url","image":{"url":"https://signed/u1/u/u1/resized.jpg","mime_type":"image/jpeg","extra":{"ref":"attachment:/n_tool/0","s3_key":"u/u1/resized.jpg","source_ref":"attachment:/n_asst/0"}}}`
	if len(m1.In) != 1 || string(m1.In[0]) != wantToolImg {
		t.Fatalf("tool image = %s, want %s", m1.In, wantToolImg)
	}
}

func TestHistoryInlineBudgetFallsBackToSignedURL(t *testing.T) {
	w := newWorld(t)
	fiveMiB := bytes.Repeat([]byte("a"), 5<<20)
	w.display = map[string][]byte{
		"u/u1/img1.png": fiveMiB,
		"u/u1/img2.png": fiveMiB,
	}
	w.history = convdomain.History{Rows: []convdomain.Row{
		{
			No: 1, Branch: "b1", At: at,
			Node: wire.Node{
				ID:   "n1",
				Role: wire.RoleAssistant,
				Parts: wire.Parts{
					wire.Image{Key: "u/u1/img1.png", Mime: "image/png"},
					wire.Image{Key: "u/u1/img2.png", Mime: "image/png"},
				},
			},
		},
	}}

	var raw struct {
		Messages []struct {
			Out []struct {
				Image struct {
					URL        string `json:"url"`
					Base64Data string `json:"base64data"`
				} `json:"image"`
			} `json:"assistant_output_multi_content"`
		} `json:"messages"`
	}
	if code := w.do(http.MethodGet, "/v1/sessions/b1", "", &raw); code != http.StatusOK || len(raw.Messages) != 1 || len(raw.Messages[0].Out) != 2 {
		t.Fatalf("GET = %d %+v", code, raw)
	}
	// First 5 MiB image fits within 8 MiB budget -> inlined as base64data, no signed URL.
	if raw.Messages[0].Out[0].Image.Base64Data == "" || raw.Messages[0].Out[0].Image.URL != "" {
		t.Fatalf("img1 expected inline base64data without url, got url=%q b64len=%d",
			raw.Messages[0].Out[0].Image.URL, len(raw.Messages[0].Out[0].Image.Base64Data))
	}
	// Second 5 MiB image exceeds remaining 3 MiB budget -> falls back to signed GET URL.
	if raw.Messages[0].Out[1].Image.Base64Data != "" || raw.Messages[0].Out[1].Image.URL != "https://signed/u1/u/u1/img2.png" {
		t.Fatalf("img2 expected signed URL fallback without base64data, got url=%q b64len=%d",
			raw.Messages[0].Out[1].Image.URL, len(raw.Messages[0].Out[1].Image.Base64Data))
	}
}
