package norm

import (
	"encoding/json"
	"strconv"
	"testing"
)

// activity is an http body and a stream frame carrying tree versions.
func activity(tree string, versions ...int) map[string]any {
	var frames []any
	for _, v := range versions {
		frames = append(frames, map[string]any{"event": map[string]any{
			"activities": map[string]any{tree: map[string]any{"version": json.Number(itoa(v)), "branches": []any{}}}}})
	}
	return map[string]any{"streams": map[string]any{"activity": frames}}
}

func itoa(i int) string { return strconv.Itoa(i) }

func versionsOf(t *testing.T, out map[string]any) []any {
	t.Helper()
	var got []any
	for _, f := range out["streams"].(map[string]any)["activity"].([]any) {
		acts := f.(map[string]any)["event"].(map[string]any)["activities"].(map[string]any)
		for _, a := range acts {
			got = append(got, a.(map[string]any)["version"])
		}
	}
	return got
}

func TestActivityVersionsBecomeRanks(t *testing.T) {
	tests := []struct {
		name     string
		versions []int
		want     string
	}{
		{"counts differ, order kept", []int{7, 12, 12, 40}, `[1,2,2,3]`},
		{"other counts, same order", []int{3, 4, 4, 9}, `[1,2,2,3]`},
		{"a decrease stays visible", []int{7, 40, 12}, `[1,3,2]`},
	}
	for _, tt := range tests {
		got := encode(t, versionsOf(t, Transcript(activity("tree_00112233aabb", tt.versions...))))
		if got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestNumericMessageIDsArePlaceholders(t *testing.T) {
	doc := func(user, reply int) map[string]any {
		return map[string]any{"http": []any{map[string]any{"body": map[string]any{
			"messages": []any{
				map[string]any{"id": json.Number(itoa(user)), "parent_id": nil},
				map[string]any{"id": json.Number(itoa(reply)), "parent_id": json.Number(itoa(user)),
					"branch": map[string]any{"options": []any{map[string]any{"message_id": json.Number(itoa(reply))}}}},
			},
			"path_end": json.Number(itoa(reply)), "branchParentMessageId": json.Number(itoa(user)),
			"count": json.Number("41"),
		}}}}
	}
	base := encode(t, Transcript(doc(41, 42)))
	if got := encode(t, Transcript(doc(97, 98))); got != base {
		t.Errorf("fresh ids differ:\n %s\n %s", base, got)
	}
	if got := encode(t, Transcript(doc(42, 41))); got != base {
		t.Errorf("swapped numbering differs:\n %s\n %s", base, got)
	}
	// The reply's parent pointing at itself is another structure.
	other := doc(41, 42)
	msgs := other["http"].([]any)[0].(map[string]any)["body"].(map[string]any)["messages"].([]any)
	msgs[1].(map[string]any)["parent_id"] = json.Number("42")
	if got := encode(t, Transcript(other)); got == base {
		t.Errorf("a moved parent_id compares equal: %s", got)
	}
	// A count that equals an id is not an id.
	out := Transcript(doc(41, 42))
	if c := out["http"].([]any)[0].(map[string]any)["body"].(map[string]any)["count"]; c != json.Number("41") {
		t.Errorf("count = %v", c)
	}
}

func TestURLsAndImageKeys(t *testing.T) {
	tests := []struct {
		name, a, b string
		equal      bool
	}{
		{"signed query dropped",
			"https://s3.example.com/u/images/uploaded/0a1b2c3d-0000-4000-8000-000000000001.png?X-Amz-Signature=aa&X-Amz-Expires=600",
			"https://cdn.other.net/u/images/uploaded/9f8e7d6c-0000-4000-8000-000000000002.png?X-Amz-Signature=bb", true},
		{"extension kept",
			"https://s3.example.com/u/images/uploaded/0a1b2c3d-0000-4000-8000-000000000001.png?sig=1",
			"https://s3.example.com/u/images/uploaded/0a1b2c3d-0000-4000-8000-000000000001.jpg?sig=1", false},
		{"bare key extension kept",
			"u/images/uploaded/0a1b2c3d-0000-4000-8000-000000000001.png",
			"u/images/uploaded/9f8e7d6c-0000-4000-8000-000000000002.jpg", false},
		{"bare key uuid is a placeholder",
			"u/images/uploaded/0a1b2c3d-0000-4000-8000-000000000001.png",
			"u/images/uploaded/9f8e7d6c-0000-4000-8000-000000000002.png", true},
		{"path kept", "https://h.example/a/b?x=1", "https://h.example/a/c?x=1", false},
	}
	for _, tt := range tests {
		a := encode(t, Transcript(map[string]any{"http": []any{map[string]any{"body": map[string]any{"url": tt.a}}}}))
		b := encode(t, Transcript(map[string]any{"http": []any{map[string]any{"body": map[string]any{"url": tt.b}}}}))
		if (a == b) != tt.equal {
			t.Errorf("%s: equal=%v\n %s\n %s", tt.name, a == b, a, b)
		}
	}
}

func TestUpstreamBaseURLIsAHost(t *testing.T) {
	doc := func(base string) map[string]any {
		return map[string]any{"http": []any{
			map[string]any{"body": map[string]any{"providers": []any{map[string]any{"base_url": base}}}},
			map[string]any{"body": map[string]any{"error": "dial " + base + ": refused"}},
		}}
	}
	a := encode(t, Transcript(doc("http://127.0.0.1:50111/v1")))
	if b := encode(t, Transcript(doc("http://127.0.0.1:61234/v1"))); a != b {
		t.Errorf("ports leak:\n %s\n %s", a, b)
	}
}
