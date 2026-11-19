package inbox

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

// The POST receipt is the old QueuedMessage of a pending item: no
// submission_id unless the client gave one, and the message carries only
// the extra the request named (s7, s3 goldens).
func TestQueueReceiptShape(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       map[string]any
	}{
		{name: "no submission id", body: `{"role":"user","content":[{"type":"text","text":"also check the docs"}]}`,
			want: map[string]any{"id": 42.0, "deliver": "next_call", "status": "pending",
				"message": map[string]any{"role": "user", "content": "also check the docs"}}},
		{name: "submission id", body: `{"role":"user","content":[{"type":"text","text":"also B"}],"submission_id":"sub1"}`,
			want: map[string]any{"id": 42.0, "deliver": "next_call", "status": "pending", "submission_id": "sub1",
				"message": map[string]any{"role": "user", "content": "also B", "extra": map[string]any{"_inbox_submission_id": "sub1"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := newFake().serve(t, http.MethodPost, "/v1/sessions/b1/inbox", tc.body)
			if got := decode(t, rec.Body.String()); rec.Code != 201 || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("POST = %d %s, want %v", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}

// A delivered item's message is the old history message: extra
// {_inbox_id: seq, _inbox_kind, _inbox_submission_id, _message_uid:
// inbox_<seq>}, and message_id beside it (s7 "inbox after").
func TestDeliveredItemShape(t *testing.T) {
	for _, tc := range []struct {
		name, key, sub string
	}{
		{name: "generated key", key: string(newKey())},
		{name: "client submission id", key: "sub1", sub: "sub1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			f.items = append(f.items, item(t, 7, inboxdomain.Turn, tc.key, "also check the docs"))
			if err := f.items[0].Claim("r2", inboxdomain.RoundBoundary); err != nil {
				t.Fatal(err)
			}
			rec := f.serve(t, http.MethodGet, "/v1/sessions/b1/inbox", "")
			want := map[string]any{"id": 7.0, "deliver": "next_call", "status": "delivered", "message_id": "inbox_7",
				"message": map[string]any{"role": "user", "content": "also check the docs", "extra": map[string]any{
					"_inbox_id": 7.0, "_inbox_kind": "user_message", "_inbox_submission_id": tc.sub, "_message_uid": "inbox_7"}}}
			if tc.sub != "" {
				want["submission_id"] = tc.sub
			}
			var body struct{ Items []map[string]any }
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Items) != 1 || !reflect.DeepEqual(body.Items[0], want) {
				t.Fatalf("GET = %d %s, want item %v", rec.Code, rec.Body.String(), want)
			}
		})
	}
}
