package fakeoai

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func post(t *testing.T, s *Server, body string, header http.Header) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, s.URL()+"/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func decode(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

// sseReader yields the data payloads of an SSE body one event at a time.
type sseReader struct{ sc *bufio.Scanner }

func newSSE(r io.Reader) *sseReader { return &sseReader{sc: bufio.NewScanner(r)} }

// next returns the next data payload, or io.EOF / the read error.
func (r *sseReader) next() (string, error) {
	for r.sc.Scan() {
		line := r.sc.Text()
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			return data, nil
		}
	}
	if err := r.sc.Err(); err != nil {
		return "", err
	}
	return "", io.EOF
}

// readAll returns every payload until EOF and the error that ended it.
func (r *sseReader) readAll() ([]string, error) {
	var out []string
	for {
		d, err := r.next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, d)
	}
}

func chunkOf(t *testing.T, data string) wireCompletion {
	t.Helper()
	var c wireCompletion
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		t.Fatalf("chunk %q: %v", data, err)
	}
	return c
}

func deltaOf(t *testing.T, data string) wireMessage {
	t.Helper()
	c := chunkOf(t, data)
	if len(c.Choices) != 1 || c.Choices[0].Delta == nil {
		t.Fatalf("chunk %q: want one choice with a delta", data)
	}
	return *c.Choices[0].Delta
}
