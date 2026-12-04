package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestCatalogCompactionThresholdAutoAndCustom(t *testing.T) {
	env := newFakes()
	h := env.handler()

	// Create with window=1_000_000, max_output=128_000, default Auto compaction (0).
	res := do(t, h, alice, "POST", "/catalog", `{"key":"m-1m","name":"Model 1M","context_window":1000000,"max_output":128000}`)
	if res.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", res.Code, res.Body.String())
	}
	var got struct {
		ID                           string `json:"id"`
		Version                      int    `json:"version"`
		ContextWindow                int    `json:"context_window"`
		MaxOutput                    int    `json:"max_output"`
		CompactionThreshold          int    `json:"compaction_threshold"`
		EffectiveCompactionThreshold int    `json:"effective_compaction_threshold"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ContextWindow != 1_000_000 || got.MaxOutput != 128_000 || got.CompactionThreshold != 0 ||
		got.EffectiveCompactionThreshold != 450_000 {
		t.Fatalf("created = %+v", got)
	}

	// Patch custom threshold = 250000.
	res = do(t, h, alice, "PATCH", "/catalog/"+got.ID, `{"version":1,"compaction_threshold":250000}`)
	if res.Code != http.StatusOK {
		t.Fatalf("patch custom status=%d body=%s", res.Code, res.Body.String())
	}
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.CompactionThreshold != 250_000 || got.EffectiveCompactionThreshold != 250_000 {
		t.Fatalf("after custom = %+v", got)
	}

	// Reject threshold > window and negative threshold.
	res = do(t, h, alice, "PATCH", "/catalog/"+got.ID, `{"version":2,"compaction_threshold":2000000}`)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("over window status=%d body=%s, want 400", res.Code, res.Body.String())
	}
	res = do(t, h, alice, "PATCH", "/catalog/"+got.ID, `{"version":2,"compaction_threshold":-1}`)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("negative status=%d body=%s, want 400", res.Code, res.Body.String())
	}

	// Patch back to Auto = 0.
	res = do(t, h, alice, "PATCH", "/catalog/"+got.ID, `{"version":2,"compaction_threshold":0}`)
	if res.Code != http.StatusOK {
		t.Fatalf("patch auto status=%d body=%s", res.Code, res.Body.String())
	}
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.CompactionThreshold != 0 || got.EffectiveCompactionThreshold != 450_000 {
		t.Fatalf("after auto = %+v", got)
	}
}
