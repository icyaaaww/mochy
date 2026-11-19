package fakeup

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPacedModelTime(t *testing.T) {
	ms := time.Millisecond
	tests := []struct {
		name  string
		reply Reply
		want  time.Duration
	}{
		{"unpaced", Reply{Text: "abc", Chunks: 3}, 0},
		{"delay only", Reply{Text: "abc", Delay: 100 * ms}, 100 * ms},
		{"four chunks", Reply{Text: "abcdefgh", Chunks: 4, Delay: 100 * ms, Interval: 20 * ms}, 160 * ms},
		{"text and a call", Reply{Text: "ab", Calls: []Call{{Name: "x"}}, Delay: 10 * ms, Interval: 5 * ms}, 15 * ms},
		{"call only", Reply{Calls: []Call{{Name: "x"}}, Delay: 10 * ms, Interval: 5 * ms}, 10 * ms},
		{"empty reply", Reply{Delay: 10 * ms, Interval: 5 * ms}, 10 * ms},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.reply.Paced(); got != tt.want {
				t.Fatalf("Paced() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestStreamIsPaced reads the chunks as they arrive: the first content
// chunk after Delay, each next one Interval later.
func TestStreamIsPaced(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const delay, interval = 80 * time.Millisecond, 40 * time.Millisecond
	s.Push("p", Reply{Text: "aabbcc", Chunks: 3, Delay: delay, Interval: interval})
	body, _ := json.Marshal(map[string]any{"model": "m", "stream": true, "messages": []any{user("go " + Marker("p"))}})
	start := time.Now()
	resp, err := http.Post(s.URL()+"/chat/completions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var at []time.Duration
	var text strings.Builder
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok || line == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(line), &c) == nil && len(c.Choices) > 0 && c.Choices[0].Delta.Content != "" {
			at = append(at, time.Since(start))
			text.WriteString(c.Choices[0].Delta.Content)
		}
	}
	if text.String() != "aabbcc" || len(at) != 3 {
		t.Fatalf("got %q in %d chunks, want aabbcc in 3", text.String(), len(at))
	}
	for i, got := range at {
		if want := delay + interval*time.Duration(i); got < want {
			t.Errorf("chunk %d at %v, want no earlier than %v", i, got, want)
		}
	}
	// Each content chunk's send time is recorded, before the client read it.
	req := s.Requests()[0]
	if len(req.Sent) != 3 {
		t.Fatalf("%d send times, want 3", len(req.Sent))
	}
	for i, sent := range req.Sent {
		if got, read := sent.Sub(start), at[i]; got > read || got < delay+interval*time.Duration(i) {
			t.Errorf("chunk %d sent at %v, read at %v, paced %v", i, got, read, delay+interval*time.Duration(i))
		}
	}
	paced := Reply{Text: "aabbcc", Chunks: 3, Delay: delay, Interval: interval}.Paced()
	if mt := req.ModelTime(); mt < paced || mt > at[2] {
		t.Errorf("model time %v, want from the paced %v to the last read %v", mt, paced, at[2])
	}
}

// A reply's tool calls are content chunks too; a whole (non-streamed)
// reply is sent once. Send times stay out of a transcript.
func TestSendTimes(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("p", Reply{Text: "ab", Chunks: 2, Calls: []Call{{Name: "x", Args: "{}"}}, Interval: 5 * time.Millisecond},
		Reply{Text: "whole"})
	for _, stream := range []bool{true, false} {
		body, _ := json.Marshal(map[string]any{"model": "m", "stream": stream, "messages": []any{user("go " + Marker("p"))}})
		resp, err := http.Post(s.URL()+"/chat/completions", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	reqs := s.Requests()
	if len(reqs) != 2 || len(reqs[0].Sent) != 3 || len(reqs[1].Sent) != 1 {
		t.Fatalf("send times per request: %d requests", len(reqs))
	}
	for _, r := range reqs {
		if r.ModelTime() <= 0 {
			t.Errorf("model time %v", r.ModelTime())
		}
	}
	if (Request{}).ModelTime() != 0 {
		t.Error("a request with nothing sent has model time")
	}
	raw, _ := json.Marshal(reqs[0])
	if strings.Contains(string(raw), "Sent") || strings.Contains(string(raw), "Received") || strings.Contains(string(raw), "sent") {
		t.Errorf("send times in the transcript form: %s", raw)
	}
}
