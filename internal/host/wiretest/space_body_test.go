package wiretest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/host/domain"
)

// The cloud space takes a granted upload only whole: more than the file
// limit is 413 and a body shorter than its Content-Length (the browser
// went away mid-upload) is refused as a bad request, not stored and not
// reported as a server fault. Neither leaves an entry behind, and the
// same grant still stores a file that fits. The plan refuses a file over
// the limit before any bytes are sent, and its own body is bounded at
// 2 MiB.
func TestCloudSpaceUploadBounds(t *testing.T) {
	t.Parallel()
	const limit = 1000
	rt := assemble(t, sqliteDB(t), func(c *domain.RawConfig) { c.MaxFileSize = limit })
	c := &client{t: t, h: rt.Handler(), credential: token}
	srv := httptest.NewServer(rt.Handler())
	defer srv.Close()

	type planned struct {
		Files []struct {
			Status      string
			Error       string
			UploadURL   string `json:"upload_url"`
			ContentType string `json:"content_type"`
		}
	}
	var plan planned
	c.call(http.MethodPost, "/api/v1/cloud-space/upload-plan", map[string]any{"files": []map[string]any{
		{"rel": "fits.txt", "size": limit, "content_type": "text/plain"},
		{"rel": "over.txt", "size": limit + 1, "content_type": "text/plain"},
	}}, http.StatusOK, &plan)
	if len(plan.Files) != 2 || plan.Files[0].Status != "upload" || plan.Files[1].Status != "rejected" ||
		plan.Files[1].Error != "file too large: max 1000 bytes" {
		t.Fatalf("plan = %+v", plan)
	}
	url, ct := plan.Files[0].UploadURL, plan.Files[0].ContentType
	if !strings.HasPrefix(url, "/api/signed/cloud-space/") || ct != "text/plain" {
		t.Fatalf("grant url %q, content type %q", url, ct)
	}
	stored := func() int {
		t.Helper()
		var l struct{ Total int }
		c.call(http.MethodGet, "/api/v1/cloud-space/files", nil, http.StatusOK, &l)
		return l.Total
	}
	put := func(length int, body string) (int, string) {
		t.Helper()
		return rawExchange(t, srv.URL, http.MethodPut, url, length, body, "Content-Type: "+ct)
	}

	if status, raw := put(10, "abc"); status != http.StatusBadRequest || stored() != 0 {
		t.Fatalf("truncated PUT = %d %s, entries %d", status, raw, stored())
	}
	over := strings.Repeat("a", limit+1)
	if status, raw := put(len(over), over); status != http.StatusRequestEntityTooLarge || stored() != 0 {
		t.Fatalf("PUT over the limit = %d %s, entries %d", status, raw, stored())
	}
	exact := strings.Repeat("a", limit)
	if status, raw := put(len(exact), exact); status != http.StatusOK || stored() != 1 {
		t.Fatalf("PUT at the limit = %d %s, entries %d", status, raw, stored())
	}

	const planBody = `{"files":[{"rel":"a","size":1}]}`
	for _, n := range []int{2 << 20, 2<<20 + 1} {
		rec := c.request(http.MethodPost, "/api/v1/cloud-space/upload-plan", strings.Repeat(" ", n-len(planBody))+planBody, token)
		want := http.StatusOK
		if n > 2<<20 {
			want = http.StatusBadRequest
		}
		if rec.Code != want {
			t.Fatalf("plan of %d bytes = %d %.200s", n, rec.Code, rec.Body)
		}
	}
}

// The multipart upload bounds the whole request body at the file limit, as
// the old route did (old cloud_space_handler.go uploadFile): a body of
// exactly the limit is stored, one byte more is 413 with the old text and
// stores nothing, and a body that is not as long as it says, either way, is
// a bad request and stores nothing, never a server fault.
func TestCloudSpaceMultipartUploadBounds(t *testing.T) {
	t.Parallel()
	const limit = 4096
	const boundary = "testboundary"
	rt := assemble(t, sqliteDB(t), func(c *domain.RawConfig) { c.MaxFileSize = limit })
	c := &client{t: t, h: rt.Handler(), credential: token}
	srv := httptest.NewServer(rt.Handler())
	defer srv.Close()
	form := func(content int) string {
		return "--" + boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.txt\"\r\nContent-Type: text/plain\r\n\r\n" +
			strings.Repeat("a", content) + "\r\n--" + boundary + "--\r\n"
	}
	headers := []string{"Authorization: Bearer " + token, "Content-Type: multipart/form-data; boundary=" + boundary}
	upload := func(length int, body string) (int, string) {
		t.Helper()
		return rawExchange(t, srv.URL, http.MethodPost, "/api/v1/cloud-space/files", length, body, headers...)
	}
	stored := func() int {
		t.Helper()
		var l struct{ Total int }
		c.call(http.MethodGet, "/api/v1/cloud-space/files", nil, http.StatusOK, &l)
		return l.Total
	}

	atLimit := form(limit - len(form(0)))
	if len(atLimit) != limit {
		t.Fatalf("the body at the limit is %d bytes", len(atLimit))
	}
	over := form(limit - len(form(0)) + 1)
	if status, raw := upload(len(over), over); status != http.StatusRequestEntityTooLarge ||
		!strings.Contains(raw, "file too large: max 4096 bytes") || stored() != 0 {
		t.Fatalf("a body one byte over the limit = %d %s, entries %d", status, raw, stored())
	}
	// Ten bytes cut the closing boundary; the last newline alone would not.
	const cut = 10
	for name, send := range map[string]struct {
		length int
		body   string
	}{"length too long": {len(atLimit), atLimit[:len(atLimit)-cut]}, "length too short": {len(atLimit) - cut, atLimit}} {
		if status, raw := upload(send.length, send.body); status != http.StatusBadRequest || stored() != 0 {
			t.Fatalf("%s = %d %s, entries %d", name, status, raw, stored())
		}
	}
	if status, raw := upload(len(atLimit), atLimit); status != http.StatusCreated || stored() != 1 {
		t.Fatalf("a body of exactly the limit = %d %s, entries %d", status, raw, stored())
	}
}

// Every JSON write the old frontend makes refuses a body that is not the
// whole JSON document as a bad request and writes nothing, whether the
// Content-Length is one byte too long for what arrives or one byte too
// short for the document; none answers a server error.
func TestTruncatedJSONWritesNothing(t *testing.T) {
	t.Parallel()
	rt := assemble(t, sqliteDB(t))
	c := &client{t: t, h: rt.Handler(), credential: token}
	srv := httptest.NewServer(rt.Handler())
	defer srv.Close()
	for _, route := range []struct{ name, method, path, body string }{
		{"agent", http.MethodPost, "/api/v1/agents", `{"name":"cut"}`},
		{"provider", http.MethodPost, "/api/v1/providers", `{"id":"cut","name":"cut","base_url":"https://cut.test/v1"}`},
		{"preferences", http.MethodPut, "/api/v1/preferences", `{"memory_enabled":true}`},
		{"folder", http.MethodPost, "/api/v1/cloud-space/folders", `{"path":"cut"}`},
	} {
		t.Run(route.name, func(t *testing.T) {
			headers := []string{"Authorization: Bearer " + token, "Content-Type: application/json"}
			n := len(route.body)
			for name, send := range map[string]struct {
				length int
				body   string
			}{"length too long": {n, route.body[:n-1]}, "length too short": {n - 1, route.body}} {
				status, raw := rawExchange(t, srv.URL, route.method, route.path, send.length, send.body, headers...)
				if status != http.StatusBadRequest {
					t.Fatalf("%s: %d %s", name, status, raw)
				}
			}
		})
	}
	var agents struct {
		Agents []json.RawMessage
	}
	var providers []json.RawMessage
	c.call(http.MethodGet, "/api/v1/agents", nil, http.StatusOK, &agents)
	c.call(http.MethodGet, "/api/v1/providers", nil, http.StatusOK, &providers)
	var folders struct{ Total int }
	c.call(http.MethodGet, "/api/v1/cloud-space/files", nil, http.StatusOK, &folders)
	if len(providers) != 0 || folders.Total != 0 || len(agents.Agents) != 0 {
		t.Fatalf("a cut body wrote: agents %d, providers %d, entries %d", len(agents.Agents), len(providers), folders.Total)
	}
}
