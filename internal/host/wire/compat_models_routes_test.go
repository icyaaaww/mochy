package wire

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// fallback sends one request and reports whether the answer is the compat
// fallback 404.
func fallback(t *testing.T, p *compatProc, method, path, body string) (int, bool) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, p.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := testClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var b struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(raw, &b)
	return resp.StatusCode, resp.StatusCode == http.StatusNotFound && b.Code == "NOT_FOUND"
}
