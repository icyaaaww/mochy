//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// chatRaw posts body to the old chat route as it is, and reads the stream
// to its terminal frame; a refusal comes back with its status and body.
func (c *client) chatRaw(body []byte) compatSeen {
	c.t.Helper()
	r := c.readCompat(http.MethodPost, "/api/v1/chat", body)
	if r.err != nil {
		c.t.Fatalf("POST /api/v1/chat (%d bytes): %v", len(body), r.err)
	}
	if r.code == http.StatusOK && r.terminal() == "" {
		c.t.Fatalf("the chat stream ended without a terminal frame after %v", r.frames)
	}
	return r
}

// hostileBody is an old chat body for preset with one user message whose
// text is the JSON string literal textLit (so it may hold bytes json.Marshal
// would not write), session when set, and more members spliced into the
// top level and into forwardedProps (each starts with a comma).
func hostileBody(preset, session, textLit, top, props string) []byte {
	var b strings.Builder
	b.WriteString(`{"runId":` + strconv.Quote(key()))
	if session != "" {
		b.WriteString(`,"sessionId":` + strconv.Quote(session))
	}
	b.WriteString(`,"messages":[{"role":"user","content":[{"type":"text","text":` + textLit + `}]}]`)
	b.WriteString(`,"forwardedProps":{"agent":` + strconv.Quote(preset) + `,"mode":"agent"` + props + `}` + top + `}`)
	return []byte(b.String())
}

// hasNUL reports whether any string in the decoded JSON v holds a NUL.
func hasNUL(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.ContainsRune(x, 0)
	case []any:
		for _, e := range x {
			if hasNUL(e) {
				return true
			}
		}
	case map[string]any:
		for k, e := range x {
			if strings.ContainsRune(k, 0) || hasNUL(e) {
				return true
			}
		}
	}
	return false
}

// nested is depth arrays inside each other.
func nested(depth int) string { return strings.Repeat("[", depth) + strings.Repeat("]", depth) }

// upstreamTexts are the message texts of the last chat request up got.
func upstreamTexts(t *testing.T, up *fakeoai.Server) []string {
	t.Helper()
	chat := up.ChatRequests()
	if len(chat) == 0 {
		t.Fatal("the upstream got no chat request")
	}
	last := chat[len(chat)-1].Body
	var req struct {
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(last, &req); err != nil {
		t.Fatalf("upstream body %.200q: %v", last, err)
	}
	var out []string
	for _, m := range req.Messages {
		if s, ok := m.Content.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func mustFinish(t *testing.T, r compatSeen, what string) {
	t.Helper()
	if r.code != http.StatusOK || len(r.frames) == 0 || r.frames[len(r.frames)-1] != "RUN_FINISHED" {
		t.Fatalf("%s: status %d, frames %v, body %v; want a run that finishes", what, r.code, r.frames, r.body)
	}
}

// Hostile input to the old chat route, on both engines. A NUL in the
// user's text and in the model's reply is stored as U+FFFD (a NUL cannot
// be stored in PostgreSQL text and jsonb, and a message that fails to
// write fails the same way on every retry; TestHostileAnswerText has the
// NUL that reaches a tool's display); a NUL escape in a tool call's
// arguments is only text and the run goes on; invalid
// UTF-8 becomes U+FFFD in the decoder; an 8 MB message and 1000 levels of
// nesting in members the route ignores are accepted, as the old route
// accepted them; nesting past the decoder's limit is the old 400
// invalid_request_body. After each, the branch takes a follow-up, the list
// reads, and the server is alive.
func TestHostileChatInput(t *testing.T) {
	t.Parallel()
	const fffd = "�"
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			up := fakeoai.New(t)
			s := startServer(t, "server", eng.dsn(t), filepath.Join(t.TempDir(), "state"))
			preset := s.configure(up, "todo")
			// run posts body and expects a run that finishes with replies.
			run := func(t *testing.T, body []byte, replies ...fakeoai.Reply) compatSeen {
				t.Helper()
				up.Enqueue(replies...)
				r := s.chatRaw(body)
				mustFinish(t, r, "the hostile message")
				return r
			}
			followUp := func(t *testing.T, session string) {
				t.Helper()
				up.Enqueue(fakeoai.Text("still here"))
				mustFinish(t, s.chatRaw(hostileBody(preset, session, `"and again"`, "", "")), "the follow-up")
			}

			t.Run("NUL in the user's text", func(t *testing.T) {
				r := run(t, hostileBody(preset, "", `"a\u0000b"`, "", ""), fakeoai.Text("ok"))
				if got := texts(s.history(r.session)); got != "a"+fffd+"b|ok" {
					t.Fatalf("history = %q", got)
				}
				if got := upstreamTexts(t, up); !strings.Contains(strings.Join(got, "|"), "a"+fffd+"b") {
					t.Fatalf("the model was sent %q", got)
				}
				for _, b := range s.activity() {
					if strings.ContainsRune(b.Title+b.LastMessage, 0) {
						t.Fatalf("the list holds a NUL: %q %q", b.Title, b.LastMessage)
					}
				}
				followUp(t, r.session)
			})

			t.Run("NUL in the model's reply", func(t *testing.T) {
				r := run(t, hostileBody(preset, "", `"say something"`, "", ""), fakeoai.Text("x\x00y"))
				if got := texts(s.history(r.session)); got != "say something|x"+fffd+"y" {
					t.Fatalf("history = %q", got)
				}
				followUp(t, r.session)
				if got := upstreamTexts(t, up); !strings.Contains(strings.Join(got, "|"), "x"+fffd+"y") {
					t.Fatalf("the follow-up sent the model %q", got)
				}
			})

			t.Run("a NUL escape in a tool call's arguments", func(t *testing.T) {
				todos := `{"todos":[{"content":"a\u0000b","activeForm":"c\u0000d","status":"in_progress"}]}`
				r := run(t, hostileBody(preset, "", `"plan it"`, "", ""),
					fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_todo", Name: "update_plan", Arguments: todos}}}, fakeoai.Text("planned"))
				h := s.history(r.session)
				if got := roles(h); got != "user assistant tool assistant" {
					t.Fatalf("history roles = %q", got)
				}
				for _, e := range h {
					var v any
					if err := json.Unmarshal(e.Raw, &v); err != nil {
						t.Fatal(err)
					}
					if hasNUL(v) {
						t.Fatalf("history holds a NUL: %s", e.Raw)
					}
				}
				followUp(t, r.session)
			})

			t.Run("invalid UTF-8", func(t *testing.T) {
				lit := []byte(`"a@b"`)
				lit = bytes.Replace(lit, []byte("@"), []byte{0xff, 0xc3}, 1)
				r := run(t, hostileBody(preset, "", string(lit), "", ""), fakeoai.Text("ok"))
				if got := texts(s.history(r.session)); got != "a"+fffd+fffd+"b|ok" {
					t.Fatalf("history = %q", got)
				}
				followUp(t, r.session)
			})

			t.Run("8 MB message", func(t *testing.T) {
				big := strings.Repeat("0123456789abcdef", 8<<20/16)
				r := run(t, hostileBody(preset, "", strconv.Quote(big), "", ""), fakeoai.Text("read it"))
				h := s.history(r.session)
				if len(h) != 2 || len(h[0].text()) != len(big) || h[0].text() != big {
					t.Fatalf("history: %d entries, first of %d bytes, want the 8 MB message whole", len(h), len(h[0].text()))
				}
				followUp(t, r.session)
			})

			t.Run("1000 levels of nesting", func(t *testing.T) {
				deep := nested(1000)
				r := run(t, hostileBody(preset, "", `"deep"`, `,"state":`+deep+`,"context":`+deep, `,"x":`+deep), fakeoai.Text("ok"))
				if got := texts(s.history(r.session)); got != "deep|ok" {
					t.Fatalf("history = %q", got)
				}
				followUp(t, r.session)
			})

			t.Run("nesting past the decoder's limit", func(t *testing.T) {
				r := s.chatRaw(hostileBody(preset, "", `"deeper"`, `,"state":`+nested(20000), ""))
				if r.code != http.StatusBadRequest || r.body["code"] != "invalid_request_body" {
					t.Fatalf("status %d, body %v, want 400 invalid_request_body", r.code, r.body)
				}
			})

			if code, _ := s.do(http.MethodGet, "/livez", nil); code != http.StatusOK {
				t.Fatalf("/livez = %d after the hostile input", code)
			}
			s.activity()
		})
	}
}

// A NUL in the free text of a user's answer takes two ways: into the
// question's card on the tool result, where JSON writes it as a \u0000
// escape, and into the tool message the model reads. Both are stored as
// U+FFFD, so the history route and the model's next request carry no NUL.
func TestHostileAnswerText(t *testing.T) {
	t.Parallel()
	const fffd = "�"
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			s, up, adm, st, ask := askScenario(t, eng)
			eventually(t, "the pending question", func() bool { return pendingQuestions(t, s, adm.Branch) == 1 })
			path := "/api/v1/sessions/" + adm.Branch + "/questions/" + ask.ToolCallID + "/answer"
			s.call(http.MethodPost, path, map[string]any{"answers": []any{
				map[string]any{"selected": []string{}, "other": "a\x00b"},
				map[string]any{"selected": []string{"Auth"}}}}, http.StatusOK, nil)
			if es := st.toEnd(t); es[len(es)-1].Type != "RUN_FINISHED" {
				t.Fatalf("run ended with %s", es[len(es)-1].Raw)
			}

			for _, e := range s.history(adm.Branch) {
				var v any
				if err := json.Unmarshal(e.Raw, &v); err != nil {
					t.Fatal(err)
				}
				if hasNUL(v) {
					t.Fatalf("history holds a NUL: %s", e.Raw)
				}
			}
			var card struct {
				Body struct {
					Display struct {
						Ask struct {
							Answers []struct {
								Other string `json:"other"`
							} `json:"answers"`
						} `json:"ask_user_question"`
					} `json:"display"`
				} `json:"body"`
			}
			for _, e := range s.history(adm.Branch) {
				if e.Body.Role == "tool" {
					if err := json.Unmarshal(e.Raw, &card); err != nil {
						t.Fatal(err)
					}
				}
			}
			if a := card.Body.Display.Ask.Answers; len(a) != 2 || a[0].Other != "a"+fffd+"b" {
				t.Fatalf("the card's answers = %+v, want the first to hold %q", a, "a"+fffd+"b")
			}
			reqs := up.Requests()
			if len(reqs) != 2 {
				t.Fatalf("upstream calls = %d, want 2", len(reqs))
			}
			if tool := lastToolMessage(t, reqs[1].Body); !strings.Contains(tool, "a"+fffd+"b") || strings.ContainsRune(tool, 0) {
				t.Fatalf("the model read %q, want the answer with U+FFFD and no NUL", tool)
			}
		})
	}
}
