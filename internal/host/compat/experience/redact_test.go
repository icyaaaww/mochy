package experience

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestUploadTurnRedactsSignedURLTokens(t *testing.T) {
	store := &fakeStore{}
	h := uploadHandler(store, optedInThenOut)
	ev := clientEvent("e1", "ui_action", consentStart.Add(time.Minute))
	ev.Meta = json.RawMessage(`{"url":"/api/signed/model-attachment?token=nested_secret_789&x=1"}`)
	body := turn(ev)
	body["summary"] = map[string]string{
		"title":   "see /api/signed/model-attachment?token=super_secret_tok_123",
		"preview": "img https://app.example.com/api/signed/model-attachment?token=another_secret_456",
		"model":   "m",
	}
	rec, _ := putTurn(t, h, turnID, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("uploadTurn = %d %s", rec.Code, rec.Body.String())
	}
	if len(store.puts) != 1 {
		t.Fatalf("stored puts = %d, want 1", len(store.puts))
	}
	raw, err := json.Marshal(map[string]any{
		"capture": store.puts[0].capture,
		"events":  store.puts[0].events,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, secret := range []string{"super_secret_tok_123", "another_secret_456", "nested_secret_789"} {
		if strings.Contains(got, secret) {
			t.Fatalf("experience upload leaked token %q in stored turn: %s", secret, got)
		}
	}
	if !strings.Contains(got, "token=[REDACTED]") {
		t.Fatalf("expected token=[REDACTED] marker in stored turn: %s", got)
	}
}
