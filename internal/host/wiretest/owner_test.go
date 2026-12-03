package wiretest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"mime/multipart"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/host/wire"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	machineproto "github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// ownerChat runs the first user's chat and returns its branch and tree.
func ownerChat(t *testing.T, c *client) (branch, tree string) {
	t.Helper()
	rec := c.request("POST", "/api/v1/chat", c.chat("private-run", "private question"), token)
	fs := frames(t, rec.Body.String())
	if len(fs) < 2 || fs[0]["type"] != "RUN_STARTED" || fs[len(fs)-1]["type"] != "RUN_FINISHED" {
		t.Fatalf("chat %d %s", rec.Code, rec.Body.String())
	}
	branch, _ = fs[0]["sessionId"].(string)
	tree, _ = fs[0]["threadId"].(string)
	if branch == "" || tree == "" {
		t.Fatalf("no branch or tree in %v", fs[0])
	}
	return branch, tree
}

// firstMessage is the number of the first message of the owner's branch.
func firstMessage(t *testing.T, c *client, branch string) int64 {
	t.Helper()
	var h struct {
		Messages []struct {
			ID int64 `json:"id"`
		} `json:"messages"`
	}
	c.call("GET", "/api/v1/sessions/"+branch, nil, 200, &h)
	if len(h.Messages) == 0 {
		t.Fatal("the branch has no message")
	}
	return h.Messages[0].ID
}

func TestOwnerBoundaryAcrossRoutes(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("private reply"))
		c := newClient(t, db, up)
		branch, tree := ownerChat(t, c)
		first := firstMessage(t, c, branch)

		machine := pairMachine(t, c)
		file, folder, key := privateFile(t, c)
		var exec string
		if err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
			return query.Of(s).QueryRow(`SELECT id FROM execution_executions WHERE branch = ? AND kind = 'run'`, branch).Scan(&exec)
		}); err != nil {
			t.Fatal(err)
		}
		// Resolve the second principal before measuring protected resource rows.
		c.request("GET", "/api/v1/sessions/active", "", otherToken)
		cases := []struct {
			method, path, body string
			status             int
		}{
			{"GET", "/api/v1/sessions/" + branch, "", 403},
			{"GET", "/api/v1/sessions/" + branch + "/tree", "", 403},
			{"GET", "/api/v1/sessions/" + branch + "/leaf", "", 403},
			{"GET", "/api/v1/sessions/" + branch + "/events", "", 404},
			{"PATCH", "/api/v1/sessions/" + branch, `{"pinned":true}`, 403},
			{"DELETE", "/api/v1/sessions/" + branch, "", 403},
			{"POST", "/api/v1/sessions/" + branch + "/cancel", "", 404},
			{"POST", "/api/v1/sessions/" + branch + "/switch-channel", `{}`, 404},
			{"GET", "/api/v1/sessions/" + branch + "/inbox", "", 403},
			{"POST", "/api/v1/sessions/" + branch + "/inbox", `{"content":"private edit"}`, 403},
			{"PATCH", "/api/v1/sessions/" + branch + "/inbox/1", `{"deliver":"next_call"}`, 403},
			{"DELETE", "/api/v1/sessions/" + branch + "/inbox/1", "", 403},
			{"GET", "/api/v1/sessions/" + branch + "/questions", "", 404},
			{"POST", "/api/v1/sessions/" + branch + "/questions/q/answer", `{"answers":[]}`, 404},
			{"POST", "/api/v1/sessions/" + branch + "/questions/q/presence", `{"engaged":true}`, 404},
			{"GET", "/api/v1/sessions/" + branch + "/tasks", "", 403},
			{"POST", "/api/v1/sessions/" + branch + "/tasks/task/cancel", "", 403},
			{"PUT", "/api/v1/sessions/" + branch + "/read", `{"read":true}`, 403},
			{"POST", "/api/v1/sessions/" + tree + "/read", `{"run_ids":["private-run"]}`, 404},
			{"GET", "/api/v1/agents/" + c.agent, "", 404},
			{"PUT", "/api/v1/agents/" + c.agent, `{"name":"changed"}`, 404},
			{"DELETE", "/api/v1/agents/" + c.agent, "", 404},
			{"PUT", "/api/v1/providers/" + c.channel, `{"name":"changed"}`, 404},
			{"DELETE", "/api/v1/providers/" + c.channel, "", 404},
			{"POST", "/api/v1/providers/" + c.channel + "/bindings", `{"model_id":"` + c.model + `"}`, 404},
			{"PUT", "/api/v1/models/" + c.model, `{"name":"changed"}`, 404},
			{"DELETE", "/api/v1/models/" + c.model, "", 404},
			{"GET", "/api/executions/" + exec, "", 404},
			{"GET", "/api/executions/" + exec + "/lineage", "", 404},
			{"GET", "/api/v1/cloud-space/files/" + file + "/content", "", 403},
			{"GET", "/api/v1/cloud-space/files/" + file + "/download-url", "", 403},
			{"DELETE", "/api/v1/cloud-space/files/" + file, "", 403},
			{"DELETE", "/api/v1/cloud-space/folders/" + folder, "", 403},
			{"GET", "/api/v1/files/download-url?s3_key=" + url.QueryEscape(key), "", 403},
			{"GET", "/api/v1/models/" + c.model + "/route", "", 200},
			{"GET", "/api/v1/models/" + c.model + "/thinking", "", 200},
			{"GET", "/api/v1/providers/" + c.channel + "/balance", "", 404},
			{"PUT", "/api/v1/providers/" + c.channel + "/bindings/" + c.model, `{"api_id":"changed"}`, 404},
			{"DELETE", "/api/v1/providers/" + c.channel + "/bindings/" + c.model, "", 404},
			{"PUT", "/api/v1/providers/" + c.channel + "/bindings/", `{"api_id":"changed"}`, 404},
			{"DELETE", "/api/v1/providers/" + c.channel + "/bindings/", "", 404},
			{"GET", "/api/v1/sessions/" + branch + "/machine", "", 403},
			{"PUT", "/api/v1/sessions/" + branch + "/machine", `{"machine_id":"` + machine + `"}`, 403},

			{"POST", "/api/executions/" + exec + "/cancel", "", 404},
			{"GET", "/api/branches/" + branch + "/events", "", 404},
			{"PATCH", "/api/v1/machines/" + machine, `{"name":"changed"}`, 404},
			{"DELETE", "/api/v1/machines/" + machine, "", 404},
			{"GET", "/api/v1/containers/" + machine, "", 404},
			{"GET", "/api/v1/containers/" + machine + "/files", "", 404},
			{"GET", "/api/v1/containers/" + machine + "/files/content?path=/private", "", 404},
			{"GET", "/api/v1/containers/" + machine + "/terminal?cols=80&rows=24", "", 404},
			{"GET", "/api/v1/experience/recordings/private/bundle", "", 403},
			{"PATCH", "/api/v1/experience/recordings/private", `{}`, 403},
			{"GET", "/api/runs/" + exec, "", 404},
			{"GET", "/api/runs/" + exec + "/questions", "", 200},
			{"POST", "/api/branches/" + branch + "/continue", `{"key":"foreign-continue"}`, 403},
			{"POST", "/api/branches/" + branch + "/regenerate", `{"key":"foreign-regen"}`, 403},
			{"POST", "/api/branches/" + branch + "/regenerate", fmt.Sprintf(`{"key":"foreign-regen-at","at_no":%d}`, first), 403},
			{"POST", "/api/trees/" + tree + "/fork", fmt.Sprintf(`{"key":"foreign-fork-at","from_no":%d,"message":{"content":"private edit"}}`, first), 403},
			{"POST", "/api/trees/" + tree + "/fork", `{"key":"foreign-fork-root","from_root":true,"message":{"content":"private edit"}}`, 403},
			{"POST", "/api/activity/branches/" + branch + "/read", `{"up_to":1}`, 404},
			{"POST", "/api/activity/branches/" + branch + "/unread", `{}`, 404},
			{"POST", "/api/activity/trees/" + tree + "/ack", `{"runs":["private-run"]}`, 404},

			{"GET", "/api/branches/" + branch + "/history", "", 404},
			{"GET", "/api/trees/" + tree + "/map", "", 404},
			{"POST", "/api/branches/" + branch + "/messages", `{"key":"foreign-send","message":{"content":"private edit"}}`, 403},
			{"POST", "/api/branches/" + branch + "/send-now", `{"key":"foreign-now","message":{"content":"private edit"}}`, 403},
			{"DELETE", "/api/branches/" + branch, "", 404},
			{"GET", "/api/trees/" + tree + "/agent-draft", "", 404},
			{"PUT", "/api/trees/" + tree + "/agent-draft", `{"base":"builtin:agent","version":0,"spec":{"name":"Mine","mode":"agent"}}`, 404},
			{"PUT", "/api/trees/" + tree + "/agent-draft", `{"base":"builtin:agent","version":1,"spec":{"name":"Mine","mode":"agent"}}`, 404},
		}
		before := protectedRows(t, db)
		views := []string{"/api/v1/agents/" + c.agent, "/api/v1/sessions/" + branch, "/api/v1/machines", "/api/v1/cloud-space/files"}
		snapshot := func() []string {
			var out []string
			for _, path := range views {
				r := c.request("GET", path, "", token)
				if r.Code != 200 {
					t.Fatalf("owner read %s: %d %s", path, r.Code, r.Body.String())
				}
				out = append(out, r.Body.String())
			}
			return out
		}
		saved := snapshot()
		covered := map[string]bool{}
		for _, route := range frontendRoutes(t) {
			if !strings.Contains(route, "{") {
				continue
			}
			method, path, _ := strings.Cut(route, " ")
			path = strings.ReplaceAll(path, "{$}", "")
			exp := regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(pathParameter.ReplaceAllString(path, "PARAMETER")), "PARAMETER", "[^/]+") + "$")
			for _, tc := range cases {
				path, _, _ := strings.Cut(strings.TrimPrefix(tc.path, "/api"), "?")
				if tc.method == method && exp.MatchString(path) {
					covered[route] = true
				}
			}
		}
		for route := range map[string]string{
			"POST /v1/runs/{id}/cancel":          "keys are scoped to the caller; TestCompatRunKeysAreScopedToOwner",
			"GET /v1/machines/pair/{code}":       "pairing preview is shared by the code before approval; TestPairingApproverIsTheLoginEmail",
			"GET /v1/skills/{name}":              "skill names resolve in the caller's catalog, with shared global skills; TestSkillsCatalog",
			"PUT /v1/experience/turns/{turn_id}": "turn ids are scoped to the authenticated caller; TestCompatExperience",
		} {
			covered[route] = true
		}
		for _, route := range frontendRoutes(t) {
			if strings.Contains(route, "{") && !covered[route] {
				t.Errorf("owner rule lacks a scenario: %s", route)
			}
		}
		for _, tc := range cases {
			t.Run(tc.method+tc.path, func(t *testing.T) {
				rec := c.request(tc.method, tc.path, tc.body, otherToken)
				if rec.Code != tc.status {
					t.Errorf("status %d %s, want %d", rec.Code, rec.Body.String(), tc.status)
				}
				if want, ok := map[string]string{
					"/api/v1/models/" + c.model + "/route":    `{"hops":[]}`,
					"/api/v1/models/" + c.model + "/thinking": `{"levels":[]}`,
					"/api/runs/" + exec + "/questions":        `{"questions":[]}`,
				}[tc.path]; ok && strings.TrimSpace(rec.Body.String()) != want {
					t.Errorf("private collection: %s", rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), "data:") || strings.Contains(rec.Body.String(), "private question") || strings.Contains(rec.Body.String(), "private reply") {
					t.Errorf("resource leaked: %s", rec.Body.String())
				}
				if after := protectedRows(t, db); !reflect.DeepEqual(after, before) {
					t.Errorf("rows changed: %v -> %v", before, after)
				}
				if after := snapshot(); !reflect.DeepEqual(after, saved) {
					t.Error("another owner changed a protected resource")
				}
				if rec.Code == 404 && strings.TrimSpace(rec.Body.String()) == `{"code":"NOT_FOUND","error":"not found"}` {
					t.Error("request reached route fallback")
				}
				if got := len(up.Requests()); got != 1 {
					t.Fatalf("upstream called %d times", got)
				}
			})
		}
	})
}

// A second user who names the first user's conversation on the chat stream
// gets a 200 stream of only RUN_ERROR forbidden, as the old chat answered
// (ResolveBranch, ResolveThread and CreateRunBranch gave biz.ErrForbidden
// before channelChoice read where a continue starts). Nothing is written and
// the model is not called again.
func TestAnotherOwnersChatIsRefused(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("mine"))
		c := newClient(t, db, up)
		branch, tree := ownerChat(t, c)
		first := firstMessage(t, c, branch)
		// Resolve the second principal before measuring rows.
		c.request("GET", "/api/v1/sessions/active", "", otherToken)
		rows, calls := protectedRows(t, db), len(up.Requests())
		for _, tc := range []struct {
			name string
			set  map[string]any
		}{
			{"session", map[string]any{"sessionId": branch}},
			{"thread", map[string]any{"threadId": tree}},
			{"session and thread", map[string]any{"sessionId": branch, "threadId": tree}},
			{"continue", map[string]any{"sessionId": branch, "continue": true}},
			{"continue switching channel", map[string]any{"sessionId": branch, "continue": true, "switchChannel": true, "channel": "fake"}},
			{"regenerate", map[string]any{"sessionId": branch, "regenerate": true}},
			{"regenerate by thread", map[string]any{"threadId": tree, "regenerate": true}},
			{"regenerate at a message", map[string]any{"sessionId": branch, "threadId": tree, "regenerate": true, "branchParentMessageId": first}},
			{"fork at a message", map[string]any{"threadId": tree, "branchParentMessageId": first}},
			{"fork from the root", map[string]any{"threadId": tree, "branchFromRoot": true}},
		} {
			// The second user has no agent of the first's: a chat-mode request.
			body := map[string]any{"runId": "run-b", "forwardedProps": map[string]any{"mode": "chat"},
				"messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "let me in"}}}}}
			maps.Copy(body, tc.set)
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rec := c.request("POST", "/api/v1/chat", string(raw), otherToken)
			fs := frames(t, rec.Body.String())
			if rec.Code != 200 || len(fs) != 1 || fs[0]["type"] != "RUN_ERROR" || fs[0]["code"] != "forbidden" {
				t.Errorf("chat %s = %d %s, want only RUN_ERROR forbidden", tc.name, rec.Code, rec.Body.String())
			}
			if after := protectedRows(t, db); !reflect.DeepEqual(after, rows) {
				t.Errorf("chat %s wrote rows: %v -> %v", tc.name, rows, after)
			}
		}
		if got := len(up.Requests()); got != calls {
			t.Errorf("the model was called %d more times", got-calls)
		}
	})
}

func protectedRows(t *testing.T, db store.DB) []int {
	t.Helper()
	tables := []string{"conv_branches", "conv_log", "inbox_items", "execution_runs", "execution_executions", "model_routes", "agent_drafts", "machine_machines"}
	rows := make([]int, len(tables))
	err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		for i, table := range tables {
			if err := query.Of(s).QueryRow(fmt.Sprintf("SELECT count(*) FROM %s", table)).Scan(&rows[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// Pairing is public until approval, while poll and finalize prove possession
// of the device key independently of the account bearer.
func pairMachine(t *testing.T, c *client) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	call := func(path string, body any, status int, out any) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := c.request("POST", "/api"+path, string(raw), "")
		if r.Code != status {
			t.Fatalf("device %s: %d %s", path, r.Code, r.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(r.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var start machineproto.PairStartResponse
	call(machineproto.PathPairStart, machineproto.PairStartRequest{PublicKey: pub, Hostname: "private-computer", OS: "linux", Arch: "arm64", ClientVersion: "test"}, 200, &start)
	for _, path := range []string{machineproto.PathPairPoll, machineproto.PathPairFinalize} {
		call(path, machineproto.PairSignedRequest{PairID: start.PairID, Sig: make([]byte, ed25519.SignatureSize)}, 401, nil)
	}
	c.call("POST", "/api/v1/machines/pair/confirm", map[string]string{"code": start.Code, "name": "private-computer"}, 200, nil)
	var finalized machineproto.PairFinalizeResponse
	call(machineproto.PathPairFinalize, machineproto.PairSignedRequest{PairID: start.PairID, Sig: ed25519.Sign(priv, machinedomain.PairSigningBytes(machinedomain.PairingID(start.PairID), machinedomain.PairActionFinalize))}, 200, &finalized)
	return finalized.MachineID
}

func privateFile(t *testing.T, c *client) (file, folder, key string) {
	t.Helper()
	var created struct {
		ID string `json:"id"`
	}
	c.call("POST", "/api/v1/cloud-space/folders", map[string]string{"path": "private"}, 201, &created)
	folder = created.ID
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "private.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("private file content")); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField("path", "private"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := c.request("POST", "/api/v1/cloud-space/files", body.String(), token, "Content-Type", form.FormDataContentType())
	if r.Code != 201 {
		t.Fatalf("upload: %d %s", r.Code, r.Body.String())
	}
	if err := json.Unmarshal(r.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	return created.ID, folder, string(raw)
}
