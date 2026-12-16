package wire

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/inbox"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// inboxAPI serves the compat inbox routes over r's stores as keyOwner.
func (r *keyRig) inboxAPI() func(t *testing.T, method, path, body string) (int, map[string]any) {
	s := r.s
	svc := kit.Services{Admission: r.admit, SendNow: runapp.NewSendNow(r.admit),
		Inbox: kit.Inbox{Withdraw: inboxapp.NewWithdrawItem(s.inboxTx), Turns: inboxapp.NewListTurns(s.Inbox),
			ItemAt: inboxapp.NewItemAt(s.Inbox), SetDelivery: inboxapp.NewSetDelivery(s.inboxTx)},
		Branches: s.Conv, Runs: s.Runs, Files: s.Files.Keys}
	mux := http.NewServeMux()
	inbox.Register(mux, svc)
	return func(t *testing.T, method, path, body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		mux.ServeHTTP(rec, req.WithContext(identity.WithPrincipal(req.Context(), keyOwner)))
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("%s %s: %d %q", method, path, rec.Code, rec.Body.String())
		}
		return rec.Code, m
	}
}

// The old inbox contract on the real stores: a message queued on a busy
// branch is a pending next_call item keyed by its submission id; a retry
// returns it; PATCH defers it; DELETE withdraws it twice; someone else's
// branch is 403; the queued turn carries its request's config for a wake.
func TestCompatInboxContract(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		r := newKeyRig(t, db)
		run, err := r.newTree(t, "busy")
		if err != nil {
			t.Fatal(err)
		}
		api := r.inboxAPI()
		base := "/v1/sessions/" + string(run.Branch) + "/inbox"
		body := `{"role":"user","content":[{"type":"text","text":"also B"}],"submission_id":"sub1"}`
		code, v := api(t, http.MethodPost, base, body)
		if code != 201 || v["deliver"] != "next_call" || v["status"] != "pending" || v["submission_id"] != "sub1" {
			t.Fatalf("POST = %d %v", code, v)
		}
		id := v["id"].(float64)
		if code, again := api(t, http.MethodPost, base, body); code != 201 || again["id"] != id {
			t.Fatalf("retried POST = %d %v, want the same item", code, again)
		}
		_, list := api(t, http.MethodGet, base, "")
		// The run's own message waits for its first attempt's claim, but the
		// old inbox never listed the chat's admitted message.
		if items := list["items"].([]any); len(items) != 1 || items[0].(map[string]any)["submission_id"] != "sub1" {
			t.Fatalf("GET items %v, want only the queued turn", items)
		}
		item := base + "/" + jsonNum(id)
		if code, v := api(t, http.MethodPatch, item, `{"deliver":"run_end"}`); code != 200 || v["deliver"] != "run_end" {
			t.Fatalf("PATCH = %d %v", code, v)
		}
		it := r.item(t, "sub1")
		if it.Delivery() != inboxdomain.DeliverRunEnd || len(it.Config()) == 0 {
			t.Fatalf("stored %s with config %q", it.Delivery(), it.Config())
		}
		cfg, _, err := rundomain.DecodeTurnConfig(it.Config())
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := agentapp.DecodeRunConfig(cfg.Body)
		if err != nil || resolved.Mode != agentdomain.ModeChat {
			t.Fatalf("receipt config %+v, %v", resolved, err)
		}
		for range 2 {
			if code, v := api(t, http.MethodDelete, item, ""); code != 200 || v["status"] != "withdrawn" {
				t.Fatalf("DELETE = %d %v", code, v)
			}
		}
		if code, v := api(t, http.MethodPatch, item, `{"deliver":"now"}`); code != 409 || v["code"] != "INBOX_NOT_PENDING" {
			t.Fatalf("PATCH withdrawn = %d %v", code, v)
		}
		other, err := r.admit.AdmitRun(t.Context(), kernel.Principal{Owner: "o2"}, runapp.AdmitRunInput{Target: rundomain.NewTree(), Key: "o2k", Message: hi()})
		if err != nil {
			t.Fatal(err)
		}
		if code, _ := api(t, http.MethodPost, "/v1/sessions/"+string(other.Branch)+"/inbox", body); code != 403 {
			t.Fatalf("POST on someone else's branch = %d", code)
		}
		if code, _ := api(t, http.MethodGet, "/v1/sessions/bnope/inbox", ""); code != 404 {
			t.Fatalf("GET unknown branch = %d", code)
		}

		scope := modeldomain.OwnerScope(keyOwner.Owner)
		model, err := r.s.Model.Models.Create(t.Context(), scope, "image-model", modeldomain.Capabilities{
			Limits:     modeldomain.Limits{ContextWindow: 128000, MaxOutput: 8192},
			Modalities: modeldomain.Modalities{In: []modeldomain.Modality{modeldomain.ModalityText, modeldomain.ModalityImage}, Out: []modeldomain.Modality{modeldomain.ModalityText}},
		})
		if err != nil {
			t.Fatal(err)
		}
		r.config.model = agentdomain.CatalogModelID(model.ID)
		const pixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
		imgBody := `{"role":"user","submission_id":"sub-img","content":[{"type":"binary","mimeType":"image/png","data":"` + pixelPNG + `"}]}`
		code, imgQueued := api(t, http.MethodPost, base, imgBody)
		if code != 201 {
			t.Fatalf("POST image = %d %v", code, imgQueued)
		}
		assertSignedInboxImage := func(where string, item map[string]any) {
			t.Helper()
			m, _ := item["message"].(map[string]any)
			parts, _ := m["user_input_multi_content"].([]any)
			if len(parts) != 1 {
				t.Fatalf("%s parts = %v", where, m)
			}
			part, _ := parts[0].(map[string]any)
			img, _ := part["image"].(map[string]any)
			extra, _ := img["extra"].(map[string]any)
			url, _ := img["url"].(string)
			key, _ := extra["s3_key"].(string)
			if url == "" || key == "" || img["mime_type"] != "image/png" {
				t.Fatalf("%s image = %v", where, img)
			}
		}
		assertSignedInboxImage("POST", imgQueued)
		imgID := base + "/" + jsonNum(imgQueued["id"].(float64))
		code, imgPatched := api(t, http.MethodPatch, imgID, `{"deliver":"run_end"}`)
		if code != 200 {
			t.Fatalf("PATCH image = %d %v", code, imgPatched)
		}
		assertSignedInboxImage("PATCH", imgPatched)
		_, imgList := api(t, http.MethodGet, base+"?submission_id=sub-img", "")
		if items, _ := imgList["items"].([]any); len(items) != 1 {
			t.Fatalf("GET image items = %v", imgList)
		} else {
			assertSignedInboxImage("GET", items[0].(map[string]any))
		}
		// Switching the model to text-only conversational still admits images (folded at projection),
		// while switching to a reference-less pure-image T2I model rejects them.
		mvText, err := r.s.Model.Models.UpdateCapabilities(t.Context(), scope, model.ID, model.Version, modeldomain.Capabilities{
			Limits:     modeldomain.Limits{ContextWindow: 128000, MaxOutput: 8192},
			Modalities: modeldomain.Modalities{In: []modeldomain.Modality{modeldomain.ModalityText}, Out: []modeldomain.Modality{modeldomain.ModalityText}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if code, admitted := api(t, http.MethodPost, base, strings.Replace(imgBody, "sub-img", "sub-text-only", 1)); code != http.StatusCreated {
			t.Fatalf("text-only conversational image admission = %d %v, want 201", code, admitted)
		}
		_, err = r.s.Model.Models.UpdateCapabilities(t.Context(), scope, mvText.ID, mvText.Version, modeldomain.Capabilities{
			Limits:     modeldomain.Limits{ContextWindow: 128000, MaxOutput: 8192},
			Modalities: modeldomain.Modalities{In: []modeldomain.Modality{modeldomain.ModalityText}, Out: []modeldomain.Modality{modeldomain.ModalityImage}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if code, rejected := api(t, http.MethodPost, base, strings.Replace(imgBody, "sub-img", "sub-no-image", 1)); code != http.StatusBadRequest || rejected["error"] != "model image-model does not support image input" {
			t.Fatalf("image capability refusal = %d %v", code, rejected)
		}
	})
}

func (r *keyRig) item(t *testing.T, key inboxdomain.IdempotencyKey) inboxdomain.Item {
	t.Helper()
	var it inboxdomain.Item
	inboxTx(t, r.s.DB, r.s.Inbox, func(ctx context.Context, rp inboxapp.Repos) (err error) {
		it, _, err = rp.Items.Get(ctx, inboxdomain.ItemIDFor("o1", key))
		return err
	})
	return it
}

func jsonNum(f float64) string { b, _ := json.Marshal(f); return string(b) }
