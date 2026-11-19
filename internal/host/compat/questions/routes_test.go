package questions

import (
	"encoding/json"
	"errors"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
)

func code(t *testing.T, body string) string {
	t.Helper()
	var resp map[string]string
	_ = json.Unmarshal([]byte(body), &resp)
	return resp["code"]
}

// Port of TestQuestionRoutes (code:inbox#22): the old paths, bodies,
// statuses and codes; a 500 hides its detail.
func TestQuestionRoutes(t *testing.T) {
	const answer = `{"answers":[{"selected":["MySQL"]},{"selected":[],"other":"Chat"}]}`
	const base = "/v1/sessions/b1/questions/call_1/"
	for _, c := range []struct {
		name, who, path, body, code string
		err                         error
		status, calls               int
	}{
		{name: "answer", who: "alice", path: "answer", body: answer, status: 200, calls: 1},
		{name: "presence", who: "alice", path: "presence", body: `{"client":"tab","watching":true}`, status: 204, calls: 1},
		{name: "malformed body", who: "alice", path: "answer", body: `{`, status: 400, code: codeInvalidAnswer},
		{name: "malformed presence", who: "alice", path: "presence", body: `{`, status: 400, code: codeInvalidPresence},
		{name: "invalid presence", who: "alice", path: "presence", body: `{"client":""}`, err: inboxdomain.ErrInvalidPresence,
			status: 400, calls: 1, code: codeInvalidPresence},
		{name: "invalid answer", who: "alice", path: "answer", body: answer, err: inboxdomain.ErrInvalidAnswer, status: 400,
			calls: 1, code: codeInvalidAnswer},
		{name: "already settled", who: "alice", path: "answer", body: answer, err: inboxapp.ErrAlreadySettled, status: 409,
			calls: 1, code: "QUESTION_NOT_PENDING"},
		{name: "anonymous", path: "presence", body: `{"client":"tab"}`, status: 403, code: "forbidden"},
		{name: "unknown call", who: "alice", path: "../call_9/answer", body: answer, status: 409, code: "QUESTION_NOT_PENDING"},
		{name: "internal error hides detail", who: "alice", path: "answer", body: answer, err: errors.New("secret"), status: 500,
			calls: 1, code: "INTERNAL"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld()
			w.err = c.err
			path := base + c.path
			if strings.HasPrefix(c.path, "../") {
				path = "/v1/sessions/b1/questions/" + strings.TrimPrefix(c.path, "../")
			}
			rec := serve(w, nil, c.who, http.MethodPost, path, c.body)
			if rec.Code != c.status || len(w.calls) != c.calls {
				t.Fatalf("status %d calls %v body %s", rec.Code, w.calls, rec.Body)
			}
			if c.code != "" && (code(t, rec.Body.String()) != c.code || strings.Contains(rec.Body.String(), "secret")) {
				t.Fatalf("body %s, want code %s", rec.Body, c.code)
			}
			if c.status == 200 && strings.TrimSpace(rec.Body.String()) != `{"status":"answered"}` {
				t.Fatalf("answer body %s", rec.Body)
			}
		})
	}
	w := newWorld()
	serve(w, nil, "alice", http.MethodPost, base+"answer", answer)
	serve(w, nil, "alice", http.MethodPost, base+"presence", `{"client":"tab","watching":false,"engaged":true,"seq":42}`)
	q := asked("call_1", inboxdomain.KindQuestion)
	want := []string{"answer alice " + string(q.ID()) + " [{Labels:[MySQL] Other:} {Labels:[] Other:Chat}]",
		"presence alice " + string(q.ID()) + " {Client:tab Watching:false Engaged:true Seq:42}"}
	if strings.Join(w.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls\n%s\nwant\n%s", strings.Join(w.calls, "\n"), strings.Join(want, "\n"))
	}
	if rec := serve(w, nil, "alice", http.MethodPost, "/v1/sessions/b1/questions/call_1/activity", `{}`); rec.Code == 200 || rec.Code == 204 {
		t.Fatalf("old activity route served: %d", rec.Code)
	}
	big := `{"client":"` + strings.Repeat("x", maxBody) + `"}`
	if rec := serve(w, nil, "alice", http.MethodPost, base+"presence", big); rec.Code != 400 {
		t.Fatalf("body over 64 KiB: %d", rec.Code)
	}
}

// A settled question refuses a second answer with 409, as the old route
// did, even when it is the same answer.
func TestRepeatedAnswerIsNotPending(t *testing.T) {
	w := newWorld()
	q := w.questions["b1/call_1"]
	o, err := inboxdomain.AnswerOf(q, inboxdomain.Answer{Selections: []inboxdomain.Selection{{Labels: []string{"MySQL"}}, {Other: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	w.outcomes[q.ID()] = o
	rec := serve(w, nil, "alice", http.MethodPost, "/v1/sessions/b1/questions/call_1/answer",
		`{"answers":[{"selected":["MySQL"]},{"selected":[],"other":"x"}]}`)
	if rec.Code != 409 || code(t, rec.Body.String()) != "QUESTION_NOT_PENDING" || len(w.calls) != 0 {
		t.Fatalf("%d %s calls %v", rec.Code, rec.Body, w.calls)
	}
}

// Row 18 and code:inbox#21: someone else's branch and a missing one give
// the same 404 text on every route.
func TestOwnershipReadsAsMissing(t *testing.T) {
	for _, r := range []struct{ method, path, body string }{
		{http.MethodPost, "/questions/call_1/answer", `{"answers":[]}`},
		{http.MethodPost, "/questions/call_1/presence", `{"client":"tab"}`},
		{http.MethodGet, "/questions", ""},
	} {
		w := newWorld()
		foreign := serve(w, nil, "alice", r.method, "/v1/sessions/b2"+r.path, r.body)
		missing := serve(w, nil, "alice", r.method, "/v1/sessions/b9"+r.path, r.body)
		if foreign.Code != 404 || missing.Code != 404 || foreign.Body.String() != missing.Body.String() ||
			code(t, foreign.Body.String()) != "NOT_FOUND" || len(w.calls) != 0 {
			t.Fatalf("%s: foreign %d %s, missing %d %s", r.path, foreign.Code, foreign.Body, missing.Code, missing.Body)
		}
	}
}

// Port of TestQuestionRoutes_UnsupportedService: without the use cases
// every route is 503.
func TestQuestionRoutesUnavailable(t *testing.T) {
	w := newWorld()
	d := &deps{owners: w, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/v1/sessions/b1/questions/call_1/answer"}, {http.MethodGet, "/v1/sessions/b1/questions"}} {
		if rec := serve(w, d, "alice", r.method, r.path, `{}`); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d", r.path, rec.Code)
		}
	}
}

// Restores old internal/api/ask_user.go:84-150: the question routes have
// no readiness check, so while the process boots or drains an answer is
// taken and the list is served (the answer is a stored write the next
// process reads).
func TestQuestionRoutesServeWhileNotServing(t *testing.T) {
	w := newWorld()
	// Register reads nothing of Services.Ready; the routes have no gate.
	d := &deps{q: w, owners: w,
		clock: fixedClock{t0.Add(10 * time.Second)}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	answer := `{"answers":[{"selected":["MySQL"]},{"selected":[],"other":"Chat"}]}`
	if rec := serve(w, d, "alice", http.MethodPost, "/v1/sessions/b1/questions/call_1/answer", answer); rec.Code != 200 {
		t.Fatalf("answer %d %s", rec.Code, rec.Body)
	}
	if rec := serve(w, d, "alice", http.MethodGet, "/v1/sessions/b1/questions", ""); rec.Code != 200 {
		t.Fatalf("list %d %s", rec.Code, rec.Body)
	}
}

// Port of TestPendingQuestionsRoute: the open questions in the event
// shape, the countdown while nobody watches, and [] (not null) when none.
func TestPendingQuestionsRoute(t *testing.T) {
	w := newWorld()
	w.questions["b1/call_2"] = asked("call_2", inboxdomain.KindApproval)
	rec := serve(w, nil, "alice", http.MethodGet, "/v1/sessions/b1/questions", "")
	var resp struct {
		Questions []map[string]any `json:"questions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != 200 || len(resp.Questions) != 1 {
		t.Fatalf("%d %s (%v)", rec.Code, rec.Body, err)
	}
	q := resp.Questions[0]
	if q["tool_call_id"] != "call_1" || q["status"] != "pending" || q["timeout_ms"] != 30000.0 || q["expires_in_ms"] != 20000.0 {
		t.Fatalf("question %v", q)
	}
	none := serve(newWorld(), nil, "bob", http.MethodGet, "/v1/sessions/b2/questions", "")
	if none.Code != 200 || strings.TrimSpace(none.Body.String()) != `{"questions":[]}` {
		t.Fatalf("empty list %d %s", none.Code, none.Body)
	}
}

// carded is alice's pending mount approval on b1 with the server's card.
func carded(wire string) inboxdomain.Question {
	card := &inboxdomain.ApprovalPrompt{Question: "是否允许本会话使用你的电脑「Mac」？", Header: "使用电脑", Default: "拒绝",
		Options: []inboxdomain.Option{{Label: "允许"}, {Label: "拒绝"}}}
	s := inboxdomain.AskSpec{Owner: "alice", Branch: "b1", RootBranch: "b1", Run: "r1", RootRun: "r1", ToolCallID: wire + "#0",
		WireCall: wire, Policy: inboxdomain.AwayPolicy{AwayTimeout: 30 * time.Second},
		Intent: inboxdomain.AskIntent{Kind: inboxdomain.KindApproval, Approval: card,
			Subject: &inboxdomain.ApprovalSubject{Kind: inboxdomain.MountMachine, Target: "m1"}}}
	q, _, err := inboxdomain.Ask(inboxdomain.QuestionIDFor(s.Run, s.ToolCallID), s, inboxdomain.NewPresence(q0key), t0)
	if err != nil {
		panic(err)
	}
	return q
}

// Port of TestQuestionRegistry_Prompt and TestMountApprovalSurvivesRegistryRestart
// at the old routes: a pending mount approval is listed with its card (the
// prompt the old frontend renders), and picking an option is the verdict;
// a free-text answer is not.
func TestApprovalCardRoutes(t *testing.T) {
	w := newWorld()
	w.questions["b1/call_3"] = carded("call_3")
	rec := serve(w, nil, "alice", http.MethodGet, "/v1/sessions/b1/questions", "")
	var resp struct {
		Questions []struct {
			ToolCallID string `json:"tool_call_id"`
			Prompt     struct {
				Kind     string `json:"kind"`
				Question string `json:"question"`
				Default  string `json:"default"`
			} `json:"prompt"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s (%v)", rec.Code, rec.Body, err)
	}
	var found bool
	for _, q := range resp.Questions {
		if q.ToolCallID == "call_3" {
			found = q.Prompt.Kind == "mount_machine" && q.Prompt.Default == "拒绝" && strings.Contains(q.Prompt.Question, "「Mac」")
		}
	}
	if !found {
		t.Fatalf("approval not listed with its card: %s", rec.Body)
	}
	d := &deps{q: w, owners: w, clock: fixedClock{t0}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, c := range []struct{ body, want string }{
		{`{"answers":[{"selected":["允许"]}]}`, "verdict {Approve:true Scope:session}"},
		{`{"answers":[{"selected":["拒绝"]}]}`, "verdict {Approve:false Scope:}"},
		{`{"answers":[{"selected":[],"other":"sure"}]}`, "[{Labels:[] Other:sure}]"},
	} {
		w.calls = nil
		if rec := serve(w, d, "alice", http.MethodPost, "/v1/sessions/b1/questions/call_3/answer", c.body); rec.Code != 200 {
			t.Fatalf("%s: %d %s", c.body, rec.Code, rec.Body)
		}
		if len(w.calls) != 1 || !strings.HasSuffix(w.calls[0], c.want) {
			t.Fatalf("%s: calls %v, want …%s", c.body, w.calls, c.want)
		}
	}
}
