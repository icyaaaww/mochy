package experience

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/capture/domain"
)

func TestExperienceAdminRoutesRejectNonAdminBeforeReadingData(t *testing.T) {
	for name, user := range map[string]string{"non-admin": "ordinary-user", "no caller": ""} {
		store := &fakeStore{}
		mux := (&handler{store: store}).mux()
		for _, route := range [][3]string{{"GET", "/recordings", ""}, {"GET", "/recordings/private/bundle", ""},
			{"PATCH", "/recordings/private", `{}`}, {"PATCH", "/recordings/private", `{`}, {"GET", "/recordings?limit=-1", ""}} {
			if response := serve(mux, route[0], "/v1/experience"+route[1], route[2], user, false); response.Code != http.StatusForbidden || store.reads.Load() != 0 {
				t.Fatalf("%s %s %s: got %d (%d reads)", name, route[0], route[1], response.Code, store.reads.Load())
			}
		}
	}
}

// Server replay, archived attachments, paged events, export and batch upload
// are gone: their paths answer not found, also for an admin.
func TestExperienceRetiredPathsAreGone(t *testing.T) {
	mux := (&handler{store: &fakeStore{}}).mux()
	for _, route := range [][2]string{
		{"POST", "/replays"}, {"GET", "/replays/r1"}, {"GET", "/replays/r1/events"}, {"DELETE", "/replays/r1"},
		{"GET", "/attachments?key=users/alice/a.png"},
		{"GET", "/recordings/r1/events"}, {"GET", "/recordings/r1/export"}, {"POST", "/client-batches"},
	} {
		if response := serve(mux, route[0], "/v1/experience"+route[1], `{}`, "admin", true); response.Code != http.StatusNotFound {
			t.Errorf("%s %s: %d", route[0], route[1], response.Code)
		}
	}
}

// The upload is every signed-in user's own capture, not an admin route.
func TestExperienceUploadIsNotBehindTheAdminGate(t *testing.T) {
	store := &fakeStore{}
	if response, _ := putTurn(t, uploadHandler(store, optedInThenOut), turnID, turn(clientEvent("a", "ui_action", consentStart.Add(time.Minute)))); response.Code != http.StatusOK || len(store.puts) != 1 {
		t.Fatalf("got %d: %s", response.Code, response.Body.String())
	}
}

func TestExperienceListMapsFiltersAndPagesByCursor(t *testing.T) {
	cursor := &domain.CaptureCursor{StartedAt: consentStart.Add(123456 * time.Microsecond), ID: "client:alice:x"}
	store := &fakeStore{rows: []domain.Capture{{ID: "r1", Incomplete: []string{}}}, next: cursor}
	mux := (&handler{store: store}).mux()
	response := serve(mux, "GET", "/v1/experience/recordings?id=client:alice:x&source=server&run=run-1&thread=t&user=bob&model=m&regression=true&errors_only=true&from=2026-10-07T09:00:00Z&to=2026-10-08T09:00:00.5Z&limit=7", "", "admin", true)
	if response.Code != http.StatusOK {
		t.Fatalf("got %d: %s", response.Code, response.Body.String())
	}
	var page struct {
		Items      []map[string]any `json:"items"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0]["id"] != "r1" || page.NextCursor == "" {
		t.Fatalf("page %s", response.Body.String())
	}
	if _, leaked := page.Items[0]["blob_key"]; leaked {
		t.Fatal("blob key is not part of the row")
	}
	q := store.queries[0]
	if q.ID != "client:alice:x" || q.Source != "server" || q.RunID != "run-1" || q.ThreadID != "t" || q.UserID != "bob" || q.Model != "m" ||
		q.Regression == nil || !*q.Regression || !q.ErrorsOnly ||
		!q.From.Equal(consentStart) || !q.To.Equal(consentStart.Add(24*time.Hour+500*time.Millisecond)) || q.Limit != 7 || q.After != nil {
		t.Fatalf("query %+v", q)
	}
	earlier := `{"started_at":"` + cursor.StartedAt.Format(time.RFC3339Nano) + `","id":"client:alice:x"}`
	if want := base64.RawURLEncoding.EncodeToString([]byte(earlier)); page.NextCursor != want {
		t.Fatalf("next_cursor = %q, an earlier server minted %q", page.NextCursor, want)
	}
	store.next = nil
	if response = serve(mux, "GET", "/v1/experience/recordings?cursor="+page.NextCursor, "", "admin", true); response.Code != http.StatusOK {
		t.Fatalf("got %d", response.Code)
	}
	if q := store.queries[1]; q.ID != "" || q.ErrorsOnly {
		t.Fatalf("absent filters %+v, want none", q)
	}
	if after := store.queries[1].After; after == nil || !after.StartedAt.Equal(cursor.StartedAt) || after.ID != cursor.ID {
		t.Fatalf("cursor round trip %+v", after)
	}
	if strings.Contains(response.Body.String(), "next_cursor") {
		t.Fatal("last page carries a cursor")
	}
	for _, bad := range []string{"regression=maybe", "errors_only=maybe", "from=yesterday", "limit=-1", "cursor=***", "cursor=bm90IGpzb24"} {
		if response := serve(mux, "GET", "/v1/experience/recordings?"+bad, "", "admin", true); response.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", bad, response.Code)
		}
	}
}

// The bundle is the stored gzip as it is; download adds a file name.
func TestExperienceBundleStreamsStoredGzip(t *testing.T) {
	stored := []byte{0x1f, 0x8b, 0x08, 'r', 'a', 'w'}
	store := &fakeStore{bundles: map[string][]byte{"client:alice:x": stored}}
	mux := (&handler{store: store}).mux()
	response := serve(mux, "GET", "/v1/experience/recordings/client:alice:x/bundle", "", "admin", true)
	if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), stored) ||
		response.Header().Get("Content-Encoding") != "gzip" || response.Header().Get("Content-Type") != "application/json" ||
		response.Header().Get("Content-Disposition") != "" {
		t.Fatalf("got %d %v %q", response.Code, response.Header(), response.Body.Bytes())
	}
	response = serve(mux, "GET", "/v1/experience/recordings/client:alice:x/bundle?download=1", "", "admin", true)
	if got := response.Header().Get("Content-Disposition"); got != `attachment; filename="experience-client-alice-x.json"` {
		t.Fatalf("disposition %q", got)
	}
	if response = serve(mux, "GET", "/v1/experience/recordings/missing/bundle", "", "admin", true); response.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", response.Code)
	}
}

func TestExperienceAnnotate(t *testing.T) {
	store := &fakeStore{annotate: map[string]string{"r1": ""}}
	mux := (&handler{store: store}).mux()
	if response := serve(mux, "PATCH", "/v1/experience/recordings/r1", `{"name":"n\u0000","notes":"x","regression":true}`, "admin", true); response.Code != http.StatusOK || store.annotate["r1"] != "n�|x|true" {
		t.Fatalf("got %d, %q", response.Code, store.annotate["r1"])
	}
	if response := serve(mux, "PATCH", "/v1/experience/recordings/missing", `{}`, "admin", true); response.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", response.Code)
	}
	if response := serve(mux, "PATCH", "/v1/experience/recordings/r1", `{`, "admin", true); response.Code != http.StatusBadRequest {
		t.Fatalf("malformed: %d", response.Code)
	}
}
