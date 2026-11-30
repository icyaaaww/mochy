package runevent

import (
	"encoding/json"
	"strings"
	"testing"
)

// EditImages hands each image a run shows to edit, and only those: the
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

	out, changed, err := EditImages(ev(ImageContentName, `{"messageId":"m1","url":"a"}`), edit)
	if err != nil || !changed || out.ContentAt != 7 || !strings.Contains(string(out.Value), `"url":"signed:a"`) {
		t.Fatalf("image_content = %s, %v, %v", out.Value, changed, err)
	}
	meta := `{"raw":{"n":12345678901234567890,"url":"https://x"},"images":[{"url":"b"},{"url":"c"}]}`
	out, changed, err = EditImages(ev(ToolResultMetadataName, meta), edit)
	if err != nil || !changed || !strings.Contains(string(out.Value), `"n":12345678901234567890`) ||
		!strings.Contains(string(out.Value), `"url":"https://x"`) {
		t.Fatalf("tool_result_metadata = %s, %v, %v", out.Value, changed, err)
	}
	if strings.Join(seen, ",") != "a,b,c" {
		t.Fatalf("edited %v, want the image_content and both metadata images", seen)
	}

	other := ev(MessageUsageName, `{"url":"d"}`)
	if out, changed, err := EditImages(other, edit); err != nil || changed || string(out.Value) != `{"url":"d"}` {
		t.Fatalf("message_usage = %s, %v, %v, want it untouched", out.Value, changed, err)
	}
	none := ev(ToolResultMetadataName, `{"toolCallId":"c1"}`)
	if out, changed, err := EditImages(none, edit); err != nil || changed || string(out.Value) != `{"toolCallId":"c1"}` {
		t.Fatalf("metadata without images = %s, %v, %v", out.Value, changed, err)
	}
	nullVal := ev(ImageContentName, `null`)
	if out, changed, err := EditImages(nullVal, func(map[string]any) bool {
		t.Fatal("edit called on null value")
		return false
	}); err != nil || changed || string(out.Value) != `null` {
		t.Fatalf("null value = %s, %v, %v", out.Value, changed, err)
	}
	if _, _, err := EditImages(ev(ImageContentName, `{"url":`), edit); err == nil {
		t.Fatal("an undecodable value edited without error")
	}
	if _, _, err := EditImages(ev(ImageContentName, `{"url":"a"} {}`), edit); err == nil {
		t.Fatal("trailing data after JSON edited without error")
	}
}
