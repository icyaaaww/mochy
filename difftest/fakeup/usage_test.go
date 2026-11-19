package fakeup

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// usageOf posts one request to lane and returns the usage member the
// client would read: from the body, or from the last chunk that has one.
func usageOf(t *testing.T, s *Server, lane string, stream bool) map[string]int {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"model": "m", "stream": stream, "messages": []any{user("go " + Marker(lane))}})
	resp, err := http.Post(s.URL()+"/chat/completions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var found map[string]int
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "data: "); ok {
			line = v
		}
		var f struct {
			Usage map[string]int `json:"usage"`
		}
		if json.Unmarshal([]byte(line), &f) == nil && f.Usage != nil {
			found = f.Usage
		}
	}
	return found
}

func TestReplyUsage(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tests := []struct {
		name   string
		reply  Reply
		stream bool
		want   map[string]int
	}{
		{"streamed with a report", Reply{Text: "ab", Chunks: 2, Usage: &Usage{Prompt: 123, Completion: 45}}, true,
			map[string]int{"prompt_tokens": 123, "completion_tokens": 45, "total_tokens": 168}},
		{"whole with a report", Reply{Text: "ab", Usage: &Usage{Prompt: 123, Completion: 45}}, false,
			map[string]int{"prompt_tokens": 123, "completion_tokens": 45, "total_tokens": 168}},
		{"streamed without one reports nothing", Reply{Text: "ab", Chunks: 2}, true, nil},
		{"whole without one keeps the fixed report", Reply{Text: "ab"}, false,
			map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lane := "u" + string(rune('a'+i))
			s.Push(lane, tt.reply)
			got := usageOf(t, s, lane, tt.stream)
			if len(got) != len(tt.want) {
				t.Fatalf("usage %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Fatalf("usage %v, want %v", got, tt.want)
				}
			}
		})
	}
}
