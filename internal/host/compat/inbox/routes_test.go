package inbox

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func decode(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return m
}

// Port of TestQueueMessageRoute; parsing is TestQueueParsesLikeChat's.
func TestQueueMessageRoute(t *testing.T) {
	const text = `{"role":"user","content":[{"type":"text","text":"also B"}]}`
	for _, tc := range []struct {
		name, path, body, code string
		err                    error
		status, calls          int
	}{
		{name: "queued", body: `{"role":"user","content":[{"type":"text","text":"also B"}],"submission_id":"sub1"}`, status: 201, calls: 1},
		{name: "malformed body", body: `{`, status: 400, code: codeInvalidBody},
		{name: "reserved submission id", body: `{"role":"user","content":[{"type":"text","text":"a"}],"submission_id":"inbox:1"}`, status: 400},
		{name: "assistant role", body: `{"role":"assistant","content":[{"type":"text","text":"x"}]}`, status: 400},
		{name: "empty content", body: `{"role":"user","content":[{"type":"text","text":""}]}`, status: 400, code: "INVALID_INBOX_ITEM"},
		{name: "empty image part", body: `{"role":"user","content":[{"type":"binary","mimeType":"image/png"}]}`, status: 400},
		{name: "full", body: text, err: inboxdomain.ErrInboxFull, status: 429, calls: 1, code: "INBOX_CAPACITY"},
		{name: "too large", body: text, err: inboxdomain.ErrItemTooLarge, status: 400, calls: 1, code: "INVALID_INBOX_ITEM"},
		{name: "other user's branch", path: "/v1/sessions/b2/inbox", body: text, status: 403},
		{name: "unknown branch", path: "/v1/sessions/b9/inbox", body: text, status: 404, code: "NOT_FOUND"},
		{name: "storage failure hides detail", body: text, err: errors.New("pq: secret detail"), status: 500, calls: 1, code: "INTERNAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			f.sendErr = tc.err
			path := tc.path
			if path == "" {
				path = "/v1/sessions/b1/inbox"
			}
			rec := f.serve(t, http.MethodPost, path, tc.body)
			if rec.Code != tc.status || len(f.sent) != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", rec.Code, len(f.sent), rec.Body.String())
			}
			resp := decode(t, rec.Body.String())
			if tc.code != "" && resp["code"] != tc.code {
				t.Fatalf("code = %v, want %s", resp["code"], tc.code)
			}
			if strings.Contains(rec.Body.String(), "secret detail") {
				t.Fatal("internal error leaked to client")
			}
			if tc.status != 201 {
				return
			}
			in := f.sent[0]
			if in.Branch != "b1" || in.Message.Content != "also B" || in.Message.Role != "user" || in.Key == "" || !in.Queue || in.Sent != nil {
				t.Fatalf("sent %+v", in)
			}
			given := strings.Contains(tc.body, "sub1")
			if sub, ok := resp["submission_id"]; resp["id"] != 42.0 || resp["deliver"] != "next_call" || resp["status"] != "pending" ||
				ok != given || (given && sub != "sub1") {
				t.Fatalf("response %v", resp)
			}
			if given != (in.Key == "sub1") {
				t.Fatalf("key %s, want the submission id when given, a generated one otherwise", in.Key)
			}
		})
	}
}

// A queued message's image is handed to admission as the client sent it
// beside the stored form, so the request hash of a retry under the same
// submission id does not depend on whether the first attempt stored the
// image.
func TestQueueImageRetryAdmitsTheSameSentMessage(t *testing.T) {
	f := newFake()
	f.failPuts = 1
	const body = `{"role":"user","content":[{"type":"text","text":"look"},` +
		`{"type":"binary","mimeType":"image/png","data":"cG5n"}],"submission_id":"sub1"}`
	for range 2 {
		if rec := f.serve(t, http.MethodPost, "/v1/sessions/b1/inbox", body); rec.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
	if len(f.sent) != 2 {
		t.Fatalf("admissions = %d, want 2", len(f.sent))
	}
	first, second := f.sent[0], f.sent[1]
	if first.Key != "sub1" || second.Key != "sub1" {
		t.Fatalf("keys = %s, %s, want the submission id", first.Key, second.Key)
	}
	if first.Sent == nil || !reflect.DeepEqual(first.Sent, second.Sent) {
		t.Fatalf("sent forms differ:\n%#v\n%#v", first.Sent, second.Sent)
	}
	if reflect.DeepEqual(first.Message, second.Message) {
		t.Fatalf("stored forms should differ (inline, then stored): %#v", first.Message)
	}
}

// Plain text and s3_key-only queued messages leave Sent nil so admission hashes
// Message directly without constructing a duplicate message.
func TestQueueSkipsSentWithoutBinaryImages(t *testing.T) {
	for name, body := range map[string]string{
		"text only":   `{"role":"user","content":[{"type":"text","text":"hello"}],"submission_id":"sub-txt"}`,
		"s3_key only": `{"role":"user","content":[{"type":"text","text":"look"},{"type":"s3_key","s3Key":"u/o1/images/a.png","mimeType":"image/png"}],"submission_id":"sub-s3"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			if rec := f.serve(t, http.MethodPost, "/v1/sessions/b1/inbox", body); rec.Code != http.StatusCreated {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if len(f.sent) != 1 || f.sent[0].Sent != nil || f.sent[0].Message == nil {
				t.Fatalf("sent = %+v, want single admission with nil Sent", f.sent)
			}
		})
	}
}

// Port of TestWithdrawQueuedMessageRoute; a delivered item is
// TestWithdrawDelivered's.
func TestWithdrawQueuedMessageRoute(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		prep       func(t *testing.T, f *fake)
		status     int
		code       string
	}{
		{name: "withdrawn", path: "/v1/sessions/b1/inbox/7", status: 200},
		{name: "twice is still withdrawn", path: "/v1/sessions/b1/inbox/7", prep: func(t *testing.T, f *fake) { f.items[0].Withdraw() }, status: 200},
		{name: "unknown item", path: "/v1/sessions/b1/inbox/8", status: 404, code: "NOT_FOUND"},
		{name: "task notice", path: "/v1/sessions/b1/inbox/9", status: 404, code: "NOT_FOUND"},
		{name: "non-numeric id", path: "/v1/sessions/b1/inbox/abc", status: 404},
		{name: "overflowing id", path: "/v1/sessions/b1/inbox/99999999999999999999", status: 400, code: "INVALID_INBOX_ITEM"},
		{name: "other user's branch", path: "/v1/sessions/b2/inbox/7", status: 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			f.items = append(f.items, item(t, 7, inboxdomain.Turn, "k7", "draft"), item(t, 9, inboxdomain.TaskNotice, "x9", "done"))
			if tc.prep != nil {
				tc.prep(t, f)
			}
			rec := f.serve(t, http.MethodDelete, tc.path, "")
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			resp := decode(t, rec.Body.String())
			if tc.code != "" && resp["code"] != tc.code {
				t.Fatalf("code = %v, want %s", resp["code"], tc.code)
			}
			// The old view keeps the mode the item was queued with.
			if tc.status == 200 && (resp["status"] != "withdrawn" || resp["id"] != 7.0 || resp["deliver"] != "next_call" ||
				!strings.Contains(rec.Body.String(), `"draft"`)) {
				t.Fatalf("withdraw body %s", rec.Body.String())
			}
		})
	}
}

// Port of TestSetQueuedDeliveryRoute.
func TestSetQueuedDeliveryRoute(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		err              error
		status           int
		deliver          string
		takeOver         bool
	}{
		{name: "send now", path: "/v1/sessions/b1/inbox/7", body: `{"deliver":"now"}`, status: 200, deliver: "next_call", takeOver: true},
		{name: "defer to run end", path: "/v1/sessions/b1/inbox/7", body: `{"deliver":"run_end"}`, status: 200, deliver: "run_end"},
		{name: "back to next call", path: "/v1/sessions/b1/inbox/7", body: `{"deliver":"next_call"}`, status: 200, deliver: "next_call"},
		{name: "unknown mode", path: "/v1/sessions/b1/inbox/7", body: `{"deliver":"later"}`, status: 400},
		{name: "missing mode", path: "/v1/sessions/b1/inbox/7", body: `{}`, status: 400},
		{name: "malformed body", path: "/v1/sessions/b1/inbox/7", body: `{`, status: 400},
		{name: "already delivered", path: "/v1/sessions/b1/inbox/7", body: `{"deliver":"now"}`, err: inboxdomain.ErrNotPending, status: 409},
		{name: "unknown item", path: "/v1/sessions/b1/inbox/8", body: `{"deliver":"now"}`, status: 404},
		{name: "overflowing id", path: "/v1/sessions/b1/inbox/99999999999999999999", body: `{"deliver":"now"}`, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			f.items = append(f.items, item(t, 7, inboxdomain.Turn, "k7", "draft"))
			f.setErr = tc.err
			rec := f.serve(t, http.MethodPatch, tc.path, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if (len(f.takeOver) == 1) != tc.takeOver || (tc.takeOver && f.takeOver[0] != kernel.BranchID("b1")) {
				t.Fatalf("take over %v, want %v", f.takeOver, tc.takeOver)
			}
			if tc.status == 200 && decode(t, rec.Body.String())["deliver"] != tc.deliver {
				t.Fatalf("body %s, want deliver %s", rec.Body.String(), tc.deliver)
			}
		})
	}
}

// GET lists turns only, as views; a delivered one carries message_id.
func TestListRoute(t *testing.T) {
	f := newFake()
	f.items = append(f.items, item(t, 7, inboxdomain.Turn, "k7", "a"), item(t, 8, inboxdomain.TaskNotice, "x8", "done"),
		item(t, 9, inboxdomain.Turn, "k9", "b"))
	if err := f.items[0].Claim("r1", inboxdomain.Admission); err != nil {
		t.Fatal(err)
	}
	rec := f.serve(t, http.MethodGet, "/v1/sessions/b1/inbox", "")
	var body struct{ Items []view }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
		t.Fatalf("status %d body %s, %v", rec.Code, rec.Body.String(), err)
	}
	if len(body.Items) != 2 || body.Items[0].Status != "delivered" || body.Items[0].MessageID != "inbox_7" ||
		body.Items[1].Status != "pending" || body.Items[1].MessageID != "" {
		t.Fatalf("items %+v", body.Items)
	}
	rec = f.serve(t, http.MethodGet, "/v1/sessions/b1/inbox?submission_id=k9", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Items) != 1 || body.Items[0].ID != 9 {
		t.Fatalf("by submission id %s, %v", rec.Body.String(), err)
	}
	if rec = f.serve(t, http.MethodGet, "/v1/sessions/b1/inbox?submission_id=wake:x", ""); rec.Code != 400 {
		t.Fatalf("reserved submission id: %d %s", rec.Code, rec.Body.String())
	}
}
