package runevent

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// editImages hands each image a run shows to edit, and only those: the
// value of an image_content and each tool_result_metadata image. A tool's
// own fields keep their values, its large numbers exact; an event edit
// changed nothing in, or of another kind, comes back as it was.
func TestEditImagesFindsEachShownImage(t *testing.T) {
	ev := func(name, value string) Event {
		return Event{Type: Custom, Name: name, ContentAt: 7, Value: json.RawMessage(value)}
	}
	var seen []string
	edit := func(img map[string]any) bool {
		u, _ := img["url"].(string)
		seen = append(seen, u)
		img["url"] = "signed:" + u
		return true
	}

	out, changed, err := editImages(ev(ImageContentName, `{"messageId":"m1","url":"a"}`), edit)
	if err != nil || !changed || out.ContentAt != 7 || !strings.Contains(string(out.Value), `"url":"signed:a"`) {
		t.Fatalf("image_content = %s, %v, %v", out.Value, changed, err)
	}
	meta := `{"raw":{"n":12345678901234567890,"url":"https://x"},"images":[{"url":"b"},{"url":"c"}]}`
	out, changed, err = editImages(ev(ToolResultMetadataName, meta), edit)
	if err != nil || !changed || !strings.Contains(string(out.Value), `"n":12345678901234567890`) ||
		!strings.Contains(string(out.Value), `"url":"https://x"`) {
		t.Fatalf("tool_result_metadata = %s, %v, %v", out.Value, changed, err)
	}
	if strings.Join(seen, ",") != "a,b,c" {
		t.Fatalf("edited %v, want the image_content and both metadata images", seen)
	}

	other := ev(MessageUsageName, `{"url":"d"}`)
	if out, changed, err := editImages(other, edit); err != nil || changed || string(out.Value) != `{"url":"d"}` {
		t.Fatalf("message_usage = %s, %v, %v, want it untouched", out.Value, changed, err)
	}
	none := ev(ToolResultMetadataName, `{"toolCallId":"c1"}`)
	if out, changed, err := editImages(none, edit); err != nil || changed || string(out.Value) != `{"toolCallId":"c1"}` {
		t.Fatalf("metadata without images = %s, %v, %v", out.Value, changed, err)
	}
	nullVal := ev(ImageContentName, `null`)
	if out, changed, err := editImages(nullVal, func(map[string]any) bool {
		t.Fatal("edit called on null value")
		return false
	}); err != nil || changed || string(out.Value) != `null` {
		t.Fatalf("null value = %s, %v, %v", out.Value, changed, err)
	}
	if _, _, err := editImages(ev(ImageContentName, `{"url":`), edit); err == nil {
		t.Fatal("an undecodable value edited without error")
	}
	if _, _, err := editImages(ev(ImageContentName, `{"url":"a"} {}`), edit); err == nil {
		t.Fatal("trailing data after JSON edited without error")
	}
}

func TestSignImages(t *testing.T) {
	ev := func(name, value string) Event {
		return Event{Type: Custom, Name: name, ContentAt: 11, Value: json.RawMessage(value)}
	}
	sign := func(key string) (string, error) {
		switch key {
		case "k/s3":
			return "https://s3.example/" + key, nil
		case "k/local":
			return "/api/blob/" + key + "?sig=1", nil
		default:
			return "", errors.New("cannot sign")
		}
	}

	// Keyed image_content signs to S3 URL or relative localfs path and drops "key".
	for _, tc := range []struct {
		key, want string
	}{
		{"k/s3", "https://s3.example/k/s3"},
		{"k/local", "/api/blob/k/local?sig=1"},
	} {
		out, ok, err := SignImages(ev(ImageContentName, `{"messageId":"m1","mime_type":"image/png","key":"`+tc.key+`"}`), sign)
		if err != nil || !ok {
			t.Fatalf("%s: ok=%v err=%v", tc.key, ok, err)
		}
		var v map[string]any
		if err := json.Unmarshal(out.Value, &v); err != nil {
			t.Fatal(err)
		}
		if _, hasKey := v["key"]; hasKey || v["url"] != tc.want || v["messageId"] != "m1" || v["mime_type"] != "image/png" {
			t.Fatalf("%s: got %v", tc.key, v)
		}
	}

	// Failed sign drops image_content frame.
	if _, ok, err := SignImages(ev(ImageContentName, `{"messageId":"m1","mime_type":"image/png","key":"k/bad"}`), sign); err != nil || ok {
		t.Fatalf("failed image_content: ok=%v err=%v, want dropped", ok, err)
	}

	// Legacy keyless image_content with non-fetchable URL is stripped and dropped.
	if _, ok, err := SignImages(ev(ImageContentName, `{"messageId":"m1","mime_type":"image/png","url":"legacy-scheme:u/o1/i1"}`), sign); err != nil || ok {
		t.Fatalf("legacy unsigned image_content: ok=%v err=%v, want dropped", ok, err)
	}

	// Pre-signed fetchable URLs (https, http, root-relative, data:) pass through untouched.
	for _, u := range []string{"https://s3.example/a", "http://minio:9000/a", "/api/blob/a?sig=1", "data:image/png;base64,AAAA"} {
		out, ok, err := SignImages(ev(ImageContentName, `{"messageId":"m1","mime_type":"image/png","url":"`+u+`"}`), sign)
		if err != nil || !ok || !strings.Contains(string(out.Value), `"url":"`+u+`"`) {
			t.Fatalf("fetchable %q: out=%s ok=%v err=%v", u, out.Value, ok, err)
		}
	}

	// tool_result_metadata signs keyed items, drops url on failed sign and on legacy unsigned URL,
	// while keeping fetchable URLs intact.
	meta := `{"tool_call_id":"tc1","images":[` +
		`{"mime_type":"image/png","key":"k/local"},` +
		`{"mime_type":"image/png","key":"k/bad"},` +
		`{"mime_type":"image/png","url":"legacy-scheme:u/o1/old"},` +
		`{"mime_type":"image/png","url":"/api/blob/existing?sig=2"}` +
		`]}`
	out, ok, err := SignImages(ev(ToolResultMetadataName, meta), sign)
	if err != nil || !ok {
		t.Fatalf("meta: ok=%v err=%v", ok, err)
	}
	var got struct {
		ToolCallID string           `json:"tool_call_id"`
		Images     []map[string]any `json:"images"`
	}
	if err := json.Unmarshal(out.Value, &got); err != nil {
		t.Fatal(err)
	}
	if got.ToolCallID != "tc1" || len(got.Images) != 4 {
		t.Fatalf("meta = %+v", got)
	}
	if _, hasKey := got.Images[0]["key"]; hasKey || got.Images[0]["url"] != "/api/blob/k/local?sig=1" {
		t.Fatalf("img[0] = %v", got.Images[0])
	}
	if _, hasKey := got.Images[1]["key"]; hasKey {
		t.Fatalf("img[1] leaked key: %v", got.Images[1])
	}
	if _, hasURL := got.Images[1]["url"]; hasURL {
		t.Fatalf("img[1] kept url on failed sign: %v", got.Images[1])
	}
	if _, hasURL := got.Images[2]["url"]; hasURL {
		t.Fatalf("img[2] leaked legacy unsigned url: %v", got.Images[2])
	}
	if got.Images[3]["url"] != "/api/blob/existing?sig=2" {
		t.Fatalf("img[3] changed fetchable url: %v", got.Images[3])
	}

	// nil signer leaves event untouched.
	raw := ev(ImageContentName, `{"messageId":"m1","mime_type":"image/png","key":"k/s3"}`)
	if out, ok, err := SignImages(raw, nil); err != nil || !ok || string(out.Value) != string(raw.Value) {
		t.Fatalf("nil sign: out=%s ok=%v err=%v", out.Value, ok, err)
	}
}
