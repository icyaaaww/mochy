package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func TestQuestionRoutesWireCallCountdownAndApprovalCard(t *testing.T) {
	askedAt := t0
	now := t0.Add(15 * time.Second)
	env := newQTestEnv(now)

	// Structured question with internal ToolCallID != WireCall.
	q1 := env.addQuestion(t, domain.AskSpec{
		Owner: "o1", Branch: "b1", RootBranch: "b1", Run: "r1", RootRun: "r1",
		ToolCallID: "r1:1:0", WireCall: "call_wire_ask",
		Policy: domain.AwayPolicy{AwayTimeout: time.Minute},
		Intent: domain.AskIntent{
			Kind: domain.KindQuestion,
			Prompts: []domain.Prompt{{
				Header:  "DB",
				Text:    "Which database?",
				Options: []domain.Option{{Label: "Postgres"}, {Label: "SQLite"}},
			}},
		},
	}, askedAt, false)

	// Mount approval question with ApprovalCard and Subject.
	q2 := env.addQuestion(t, domain.AskSpec{
		Owner: "o1", Branch: "sub1", RootBranch: "b1", Run: "r2", RootRun: "r1",
		ToolCallID: "r2:1:0", WireCall: "call_wire_mount",
		Policy: domain.AwayPolicy{AwayTimeout: 2 * time.Minute},
		Intent: domain.AskIntent{
			Kind:    domain.KindApproval,
			Subject: &domain.ApprovalSubject{Kind: domain.MountMachine, Target: "m1", Scope: domain.ScopeSession, Label: "MacBook"},
			Approval: &domain.ApprovalPrompt{
				Question: "Allow mount MacBook?",
				Detail:   "Run commands on MacBook",
				Header:   "Device",
				Options:  []domain.Option{{Label: "Allow"}, {Label: "Deny"}},
				Default:  "Deny",
			},
		},
	}, askedAt, false)

	mux := env.mux(t)
	req := func(owner kernel.OwnerID, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if owner != "" {
			r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: owner}))
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}

	// Auth, bad ID, missing/foreign branch checks on GET /branches/{id}/questions.
	if rec := req("", http.MethodGet, "/branches/b1/questions", ""); rec.Code != 401 {
		t.Fatalf("unauth = %d, want 401", rec.Code)
	}
	if rec := req("o1", http.MethodGet, "/branches/a%20b/questions", ""); rec.Code != 400 {
		t.Fatalf("bad branch = %d, want 400", rec.Code)
	}
	if rec := req("o1", http.MethodGet, "/branches/missing/questions", ""); rec.Code != 404 {
		t.Fatalf("missing branch = %d, want 404", rec.Code)
	}
	if rec := req("o1", http.MethodGet, "/branches/b_bob/questions", ""); rec.Code != 404 {
		t.Fatalf("foreign branch = %d, want 404", rec.Code)
	}

	// Verify both GET /branches/b1/questions and GET /runs/r1/questions return enriched views.
	for _, path := range []string{"/branches/b1/questions", "/runs/r1/questions"} {
		env.byBranchCalls, env.txCalls = 0, 0
		rec := req("o1", http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
		}
		if path == "/runs/r1/questions" && (env.byBranchCalls != 0 || env.txCalls != 1) {
			t.Fatalf("%s queries: byBranch=%d tx=%d, want 0 and 1", path, env.byBranchCalls, env.txCalls)
		}
		var out struct {
			Questions []map[string]any `json:"questions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s decode: %v", path, err)
		}
		byID := map[string]map[string]any{}
		for _, item := range out.Questions {
			byID[item["id"].(string)] = item
		}
		if len(byID) != 2 {
			t.Fatalf("%s got %d questions: %s", path, len(byID), rec.Body)
		}

		// Structured question uses WireCall, not internal ToolCallID, with countdown.
		got1 := byID[string(q1.ID())]
		if got1["tool_call_id"] != "call_wire_ask" || got1["status"] != "pending" || got1["kind"] != "question" {
			t.Fatalf("%s q1 = %v", path, got1)
		}
		if got1["expires_in_ms"] != float64(45_000) || got1["timeout_ms"] != float64(60_000) {
			t.Fatalf("%s q1 countdown = (%v, %v)", path, got1["expires_in_ms"], got1["timeout_ms"])
		}
		if len(got1["prompts"].([]any)) != 1 || got1["prompt"] != nil || got1["subject"] != nil {
			t.Fatalf("%s q1 prompts/prompt/subject = %v", path, got1)
		}

		// Approval question carries ApprovalCard in prompt and keeps subject.
		got2 := byID[string(q2.ID())]
		if got2["tool_call_id"] != "call_wire_mount" || got2["status"] != "pending" || got2["kind"] != "approval" {
			t.Fatalf("%s q2 = %v", path, got2)
		}
		if got2["expires_in_ms"] != float64(105_000) || got2["timeout_ms"] != float64(120_000) {
			t.Fatalf("%s q2 countdown = (%v, %v)", path, got2["expires_in_ms"], got2["timeout_ms"])
		}
		card, ok := got2["prompt"].(map[string]any)
		if !ok || card["kind"] != "mount_machine" || card["question"] != "Allow mount MacBook?" || card["default"] != "Deny" {
			t.Fatalf("%s q2 approval card = %v", path, got2["prompt"])
		}
		subj, ok := got2["subject"].(map[string]any)
		if !ok || subj["kind"] != "mount_machine" || subj["target"] != "m1" || subj["label"] != "MacBook" {
			t.Fatalf("%s q2 subject = %v", path, got2["subject"])
		}
	}

	// Past deadline clamps expires_in_ms to 0 (never negative, never omitted).
	env.clock.AdvanceTo(now.Add(5 * time.Minute))
	rec := req("o1", http.MethodGet, "/branches/b1/questions", "")
	var past struct {
		Questions []map[string]any `json:"questions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &past); err != nil {
		t.Fatal(err)
	}
	for _, item := range past.Questions {
		if item["expires_in_ms"] != float64(0) {
			t.Fatalf("expired countdown = %v, want 0", item["expires_in_ms"])
		}
	}

	// Active presence lease hides expires_in_ms and timeout_ms on both endpoints.
	key := domain.PresenceKey{Owner: "o1", RootRun: "r1"}
	env.presence[key] = domain.RestorePresence(key, []domain.Lease{{Client: "tab1", Seq: 1, Until: env.clock.Now().Add(time.Minute)}})
	for _, path := range []string{"/branches/b1/questions", "/runs/r1/questions"} {
		rec := req("o1", http.MethodGet, path, "")
		if strings.Contains(rec.Body.String(), "expires_in_ms") || strings.Contains(rec.Body.String(), "timeout_ms") {
			t.Fatalf("%s while watched should omit countdown: %s", path, rec.Body)
		}
	}

	// Report presence via POST /questions/{id}/presence -> 204.
	if rec := req("o1", http.MethodPost, "/questions/"+string(q1.ID())+"/presence", `{"client":"tab2","watching":true,"seq":1}`); rec.Code != http.StatusNoContent {
		t.Fatalf("presence = %d %s, want 204", rec.Code, rec.Body)
	}

	// Answer q1 via native POST /questions/{id}/answer.
	rec = req("o1", http.MethodPost, "/questions/"+string(q1.ID())+"/answer", `{"selections":[{"labels":["Postgres"]}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"kind":"answered"`) {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body)
	}
	// Answering again is 409 Conflict.
	if rec := req("o1", http.MethodPost, "/questions/"+string(q1.ID())+"/answer", `{"selections":[{"labels":["Postgres"]}]}`); rec.Code != http.StatusConflict {
		t.Fatalf("repeat answer = %d %s, want 409", rec.Code, rec.Body)
	}
	// Answer approval q2 with verdict.
	rec = req("o1", http.MethodPost, "/questions/"+string(q2.ID())+"/answer", `{"verdict":{"approve":true,"scope":"session"}}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"approve":true`) {
		t.Fatalf("approval answer = %d %s", rec.Code, rec.Body)
	}
}

func TestQuestionEngagedOmitsCountdown(t *testing.T) {
	env := newQTestEnv(t0.Add(10 * time.Second))
	env.addQuestion(t, domain.AskSpec{
		Owner: "o1", Branch: "b1", RootBranch: "b1", Run: "r1", RootRun: "r1",
		ToolCallID: "r1:1:0", WireCall: "call_eng",
		Policy: domain.AwayPolicy{AwayTimeout: time.Minute},
		Intent: domain.AskIntent{
			Kind: domain.KindQuestion,
			Prompts: []domain.Prompt{{
				Text:    "Pick one",
				Options: []domain.Option{{Label: "A"}, {Label: "B"}},
			}},
		},
	}, t0, true)
	mux := env.mux(t)
	r := httptest.NewRequest(http.MethodGet, "/branches/b1/questions", nil)
	r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: "o1"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"engaged":true`) ||
		strings.Contains(rec.Body.String(), "expires_in_ms") ||
		strings.Contains(rec.Body.String(), "timeout_ms") {
		t.Fatalf("engaged question should omit countdown: %s", rec.Body)
	}
}
