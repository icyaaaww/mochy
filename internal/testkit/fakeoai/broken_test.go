package fakeoai

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestTimesCopiesAReply(t *testing.T) {
	busy := Fail(http.StatusServiceUnavailable, "busy")
	busy.RetryAfter = "2"
	got := Times(3, busy)
	if len(got) != 3 {
		t.Fatalf("Times(3) has %d replies", len(got))
	}
	for i, r := range got {
		if r.Status != http.StatusServiceUnavailable || r.RetryAfter != "2" {
			t.Errorf("copy %d is %d Retry-After %q, want the original reply", i, r.Status, r.RetryAfter)
		}
	}
	if n := len(Times(0, busy)); n != 0 {
		t.Fatalf("Times(0) has %d replies", n)
	}
}

func TestInjectMalformedChunk(t *testing.T) {
	tests := []struct {
		name   string
		before int
		at     int // index of the injected event among all events
	}{
		{"before the first content", 1, 1},
		{"before DONE", 3, 3}, // role, a, finish, inject, [DONE]
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New(t, Reply{Content: []string{"a"}, Inject: MalformedChunk, InjectBefore: tt.before})
			data, err := newSSE(post(t, s, streamBody, nil).Body).readAll()
			if err != nil {
				t.Fatal(err)
			}
			if len(data) != 5 || data[tt.at] != MalformedChunk || data[4] != "[DONE]" {
				t.Fatalf("events %q, want the injected one at %d and the script around it", data, tt.at)
			}
			if json.Valid([]byte(data[tt.at])) {
				t.Fatal("MalformedChunk is valid JSON")
			}
			for i, d := range data[:4] {
				if i != tt.at {
					chunkOf(t, d)
				}
			}
		})
	}
}
