package imports

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// stub builds every item and answers each with result, or err for the
// whole request.
type stub struct {
	items  []convapp.ImportItem
	built  []error
	result func(i int) convapp.ImportResult
	err    error
}

func (s *stub) Do(ctx context.Context, _ kernel.Principal, _ string, n int,
	item func(context.Context, int) (convapp.ImportItem, error)) ([]convapp.ImportResult, error) {
	if s.err != nil {
		return nil, s.err
	}
	out := make([]convapp.ImportResult, n)
	for i := range out {
		it, err := item(ctx, i)
		s.items, s.built = append(s.items, it), append(s.built, err)
		if err != nil {
			out[i] = convapp.ImportResult{Err: err}
			continue
		}
		out[i] = convapp.ImportResult{Tree: "tree", Branch: "session", Nos: []int64{42}}
		if s.result != nil {
			out[i] = s.result(i)
		}
	}
	return out, nil
}

// images keeps what PutImage stored.
type images struct {
	owner kernel.OwnerID
	mime  string
	data  []byte
	err   error
}

func (s *images) PutImage(_ context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	s.owner, s.mime = owner, mime
	s.data, _ = io.ReadAll(r)
	return "u/" + string(owner) + "/images/abc", nil
}

func serve(t *testing.T, imp importer, img *images, body string) (*httptest.ResponseRecorder, batchResponse) {
	t.Helper()
	if img == nil {
		img = &images{}
	}
	d := &deps{imports: imp, images: img, registry: wire.NewRegistry(), log: slog.New(slog.DiscardHandler)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/conversation-imports", d.importConversations)
	req := httptest.NewRequest(http.MethodPost, "/v1/conversation-imports", strings.NewReader(body))
	req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: "o"}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var resp batchResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
	}
	return rec, resp
}

func nodes(t *testing.T, it convapp.ImportItem) []wire.Node {
	t.Helper()
	out := make([]wire.Node, len(it.Raw))
	for i, r := range it.Raw {
		e, err := wire.Upcast(r)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = e.(wire.Node)
	}
	return out
}

// An invalid conversation fails alone with its index; the valid one is
// imported under its own index; the extra keys are not history (old
// TestConversationImportHandlerImportsValidItemsAndReportsInvalidItems).
func TestImportsValidAndReportsInvalid(t *testing.T) {
	s := &stub{}
	rec, resp := serve(t, s, nil, `{
		"source":"client-executor",
		"conversations":[
			{"idempotency_key":"bad","messages":[{"role":"tool","content":"x","tool_call_id":"missing"}]},
			{"idempotency_key":"good","title":"Imported","messages":[{"role":"user","content":"hello","extra":{"kept":true},"model":"m"}]}
		]
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(resp.Results) != 2 || resp.Results[0].Status != "failed" || resp.Results[0].Error.Code != codeInvalid {
		t.Fatalf("invalid result: %+v", resp.Results)
	}
	if r := resp.Results[1]; r.Index != 1 || r.Status != "imported" || r.TreeID != "tree" || r.SessionID != "session" ||
		len(r.MessageIDs) != 1 || r.MessageIDs[0] != 42 {
		t.Fatalf("valid result: %+v", r)
	}
	if len(s.items) != 1 || s.items[0].Key != "good" || s.items[0].Title != "Imported" {
		t.Fatalf("imported items: %+v", s.items)
	}
	n := nodes(t, s.items[0])
	if len(n) != 1 || n[0].Role != wire.RoleUser || n[0].Parts[0] != (wire.Text{Text: "hello"}) ||
		n[0].Origin != (wire.Origin{Model: "m"}) || n[0].Extras.Values != nil {
		t.Fatalf("node = %+v", n)
	}
}

// The old message columns become the node's Origin; the time the client
// gave is kept; a tool result names its call (old import repo rules).
func TestMessageColumns(t *testing.T) {
	s := &stub{}
	rec, _ := serve(t, s, nil, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[
		{"role":"user","content":"q","created_at":"2024-03-04T05:06:07Z"},
		{"role":"assistant","reasoning_content":"think","tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}],"model":"m","agent_id":"a1"},
		{"role":"tool","tool_call_id":"c1","tool_name":"read","content":"done"},
		{"role":"assistant","content":"ok","agent_id":"temporary"}]}]}`)
	if rec.Code != http.StatusOK || len(s.items) != 1 || s.built[0] != nil {
		t.Fatalf("status %d %s, built %v", rec.Code, rec.Body, s.built)
	}
	n := nodes(t, s.items[0])
	if n[1].Origin != (wire.Origin{Model: "m", Agent: "a1", Mode: wire.ModeAgent}) || n[3].Origin != (wire.Origin{Mode: wire.ModeChat}) {
		t.Errorf("origins %+v, %+v", n[1].Origin, n[3].Origin)
	}
	if n[1].Parts[0] != (wire.Reasoning{Text: "think"}) || n[1].Parts[1] != (wire.ToolCall{CallID: "c1", Name: "read", Args: "{}"}) {
		t.Errorf("assistant parts %+v", n[1].Parts)
	}
	if r := n[2].Parts[0].(wire.ToolResult); r.CallID != "c1" || r.Name != "read" || r.Content != "done" || r.Status != wire.ToolOK {
		t.Errorf("tool result %+v", r)
	}
	at := s.items[0].At
	if at[0].Format("2006-01-02T15:04:05Z07:00") != "2024-03-04T05:06:07Z" || !at[1].IsZero() {
		t.Errorf("times %v", at)
	}
}

// Old TestConversationImportHandlerRejectsInvalidEnvelope.
func TestRejectsInvalidEnvelope(t *testing.T) {
	for name, body := range map[string]string{
		"unknown field":       `{"source":"x","unexpected":true,"conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"x"}]}]}`,
		"unknown field deep":  `{"source":"x","conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"x","nope":1}]}]}`,
		"empty conversations": `{"source":"x","conversations":[]}`,
		"empty messages":      `{"source":"x","conversations":[{"idempotency_key":"k","messages":[]}]}`,
		"trailing json":       `{"source":"x","conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"x"}]}]} {}`,
		"blank source":        `{"source":" ","conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"x"}]}]}`,
		"long source":         `{"source":"` + strings.Repeat("s", 65) + `","conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"x"}]}]}`,
		"empty key":           `{"source":"x","conversations":[{"idempotency_key":"","messages":[{"role":"user","content":"x"}]}]}`,
		"long key":            `{"source":"x","conversations":[{"idempotency_key":"` + strings.Repeat("k", 129) + `","messages":[{"role":"user","content":"x"}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec, _ := serve(t, &stub{}, nil, body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_import_request"`) {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
		})
	}
}

// The batch bounds: 100 conversations, 2000 messages each, 10000 in all.
func TestBatchBounds(t *testing.T) {
	conv := func(key string, n int) string {
		msgs := strings.TrimSuffix(strings.Repeat(`{"role":"user","content":"x"},`, n), ",")
		return `{"idempotency_key":"` + key + `","messages":[` + msgs + `]}`
	}
	batch := func(convs ...string) string {
		return `{"source":"x","conversations":[` + strings.Join(convs, ",") + `]}`
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = conv("k", 1)
	}
	six := make([]string, 6)
	for i := range six {
		six[i] = conv("k", 2000)
	}
	for name, c := range map[string]struct {
		body string
		want int
	}{
		"100 conversations": {batch(many[:100]...), http.StatusOK},
		"101 conversations": {batch(many...), http.StatusBadRequest},
		"2000 messages":     {batch(conv("k", 2000)), http.StatusOK},
		"2001 messages":     {batch(conv("k", 2001)), http.StatusBadRequest},
		"10001 in all":      {batch(append(six[:5], conv("k", 1))...), http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			if rec, _ := serve(t, &stub{}, nil, c.body); rec.Code != c.want {
				t.Fatalf("status %d, want %d: %.200s", rec.Code, c.want, rec.Body)
			}
		})
	}
}

func TestImportBodyCap(t *testing.T) {
	const body = `{"source":"x","conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"x"}]}]}`
	for _, n := range []int{int(maxBody), int(maxBody) + 1} {
		s := &stub{}
		rec, _ := serve(t, s, nil, strings.Repeat(" ", n-len(body))+body)
		want, calls := http.StatusOK, 1
		if n > int(maxBody) {
			want, calls = http.StatusRequestEntityTooLarge, 0
		}
		if rec.Code != want || len(s.items) != calls {
			t.Fatalf("%d bytes: %d %s, items %d", n, rec.Code, rec.Body, len(s.items))
		}
	}
}

// Old TestConversationImportHandlerRejectsReservedExtraFieldsPerConversation.
func TestRejectsReservedExtraPerConversation(t *testing.T) {
	s := &stub{}
	rec, resp := serve(t, s, nil, `{"source":"x","conversations":[
		{"idempotency_key":"reserved","messages":[{"role":"user","content":"x","extra":{"hidden":true}}]},
		{"idempotency_key":"valid","messages":[{"role":"user","content":"x","extra":{"external_id":"m-1"}}]}
	]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if r := resp.Results[0]; r.Status != "failed" || r.Error.Code != codeInvalid {
		t.Fatalf("reserved field accepted: %+v", r)
	}
	if resp.Results[1].Status != "imported" || len(s.items) != 1 {
		t.Fatalf("valid item not imported: %+v", resp.Results)
	}
}

// Old TestCanonicalConversationImportRejectsAllServerReservedExtraFields,
// with the key trimmed and lowercased first.
func TestRejectsAllServerReservedExtra(t *testing.T) {
	for _, key := range []string{"hidden", "_display", "todo_reminder", "_reasoning_ms", "server_state", "_server_state", " Hidden ", "SERVER_x"} {
		err := check(conversation{Messages: []message{{Role: "user", Content: "x", Extra: map[string]any{key: true}}}})
		if err == nil || !strings.Contains(err.Error(), "reserved by the server") {
			t.Errorf("%q: %v", key, err)
		}
	}
	if err := check(conversation{Messages: []message{{Role: "user", Content: "x", Extra: map[string]any{"external_id": "m"}}}}); err != nil {
		t.Errorf("plain key: %v", err)
	}
}

// Old TestCanonicalConversationImportRequiresExactlyOneResultPerToolCall,
// and the other old shape rules.
func TestToolCallPairingAndShape(t *testing.T) {
	call := []byte(`{"id":"c1","type":"function","function":{"name":"read","arguments":"{}"}}`)
	var tc message
	if err := json.Unmarshal([]byte(`{"role":"assistant","tool_calls":[`+string(call)+`]}`), &tc); err != nil {
		t.Fatal(err)
	}
	res := func(content string) message { return message{Role: "tool", ToolCallID: "c1", Content: content} }
	for name, c := range map[string]struct {
		conv conversation
		want string
	}{
		"missing result":   {conversation{Messages: []message{tc}}, "has no tool result"},
		"duplicate result": {conversation{Messages: []message{tc, res("first"), res("second")}}, "already has a tool result"},
		"complete chain":   {conversation{Messages: []message{tc, res("done")}}, ""},
		"bad role":         {conversation{Messages: []message{{Role: "injection"}}}, "role is invalid"},
		"title on append":  {conversation{TargetSessionID: "s", Title: "t", Messages: []message{{Role: "user"}}}, "title is only allowed"},
		"result fields":    {conversation{Messages: []message{{Role: "user", ToolName: "read"}}}, "tool result fields on a non-tool"},
		"user tool call":   {conversation{Messages: []message{{Role: "user", ToolCalls: tc.ToolCalls}}}, "only allowed for assistant"},
		"repeated call":    {conversation{Messages: []message{tc, tc}}, "is duplicated"},
	} {
		err := check(c.conv)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// A system message is skipped and the rest imported: the nodes are those
// of the same conversation without it. Only system messages fail.
func TestSystemMessageSkipped(t *testing.T) {
	s := &stub{}
	_, resp := serve(t, s, nil, `{"source":"x","conversations":[
		{"idempotency_key":"sys","messages":[{"role":"system","content":"be terse"},{"role":"user","content":"q","created_at":"2024-03-04T05:06:07Z"},{"role":"assistant","content":"a"}]},
		{"idempotency_key":"plain","messages":[{"role":"user","content":"q","created_at":"2024-03-04T05:06:07Z"},{"role":"assistant","content":"a"}]},
		{"idempotency_key":"only","messages":[{"role":"system","content":"be terse"}]}]}`)
	if resp.Results[0].Status != "imported" || resp.Results[1].Status != "imported" {
		t.Fatalf("results %+v", resp.Results)
	}
	with, without := nodes(t, s.items[0]), nodes(t, s.items[1])
	if len(with) != 2 || len(without) != 2 {
		t.Fatalf("nodes %+v and %+v", with, without)
	}
	for i := range with {
		with[i].ID, without[i].ID = "", ""
		a, _ := json.Marshal(with[i])
		b, _ := json.Marshal(without[i])
		if string(a) != string(b) {
			t.Errorf("node %d: %s, want %s", i, a, b)
		}
	}
	if fmt.Sprint(s.items[0].At) != fmt.Sprint(s.items[1].At) {
		t.Errorf("times %v, want %v", s.items[0].At, s.items[1].At)
	}
	if e := resp.Results[2].Error; e == nil || e.Code != codeInvalid {
		t.Fatalf("only system: %+v", resp.Results[2])
	}
}

// Old TestConversationImportResponseHidesInternalErrors, and the codes a
// client may be told.
func TestResultCodes(t *testing.T) {
	errs := []error{errors.New("password=secret database unavailable"), convdomain.ErrImportKeyConflict,
		convdomain.ErrBranchNotFound, convdomain.ErrForbidden, convapp.ErrImportBusy, convdomain.ErrImportMalformed,
		convapp.ErrImportBusy}
	s := &stub{result: func(i int) convapp.ImportResult { return convapp.ImportResult{Err: errs[i]} }}
	convs := make([]string, len(errs)-1)
	for i := range convs {
		convs[i] = `{"idempotency_key":"k","messages":[{"role":"user","content":"x"}]}`
	}
	convs = append(convs, `{"idempotency_key":"k","target_session_id":"s","messages":[{"role":"user","content":"x"}]}`)
	_, resp := serve(t, s, nil, `{"source":"x","conversations":[`+strings.Join(convs, ",")+`]}`)
	want := []struct{ code, text string }{
		{codeInternal, internalText}, {"idempotency_conflict", "idempotency key was already used with different content"},
		{"session_not_found", "session not found"}, {"forbidden", "forbidden"},
		{"session_busy", "session is being written; retry later"}, {codeInvalid, convdomain.ErrImportMalformed.Error()},
		{"session_busy", "session is being written; retry later"},
	}
	for i, w := range want {
		if e := resp.Results[i].Error; e == nil || e.Code != w.code || e.Message != w.text {
			t.Errorf("result %d = %+v, want %+v", i, resp.Results[i], w)
		}
	}
}

// Old TestConversationImportHandlerReturnsTooManyRequests; a whole-request
// store failure is 500 without its text.
func TestRequestErrors(t *testing.T) {
	body := `{"source":"x","conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"x"}]}]}`
	rec, _ := serve(t, &stub{err: convapp.ErrImportRateLimited}, nil, body)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"rate_limited"`) {
		t.Fatalf("rate limited: %d %s", rec.Code, rec.Body)
	}
	rec, _ = serve(t, &stub{err: errors.New("password=secret")}, nil, body)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("store failure: %d %s", rec.Code, rec.Body)
	}
}

// Inline images are stored by content under the caller with the MIME type
// they declare, unchecked, and named by their blob; history keeps no bytes
// (old TestConversationImportServiceNormalizesImagesForStorage). Without an
// image nothing is stored (old ...AllowsNilImageConverter). An image that
// does not decode fails its conversation; a store failure is internal.
// Inline bytes win over a URL the same image also names.
func TestImages(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("image"))
	img := &images{}
	s := &stub{}
	_, resp := serve(t, s, img, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[
		{"role":"user","user_input_multi_content":[{"type":"text","text":"see"},{"type":"image_url","image":{"url":"https://example.com/a.png","base64data":"`+b64+`","mime_type":"image/png"}}]},
		{"role":"assistant","assistant_gen_multi_content":[{"type":"image_url","image":{"url":"https://example.com/b.png","base64data":"`+b64+`","mime_type":"image/png"}}]}]}]}`)
	if resp.Results[0].Status != "imported" || img.owner != "o" || img.mime != "image/png" || string(img.data) != "image" {
		t.Fatalf("result %+v, stored %+v", resp.Results[0], img)
	}
	n := nodes(t, s.items[0])
	if n[0].Parts[1] != (wire.Image{Key: "u/o/images/abc", Mime: "image/png"}) || n[1].Parts[0] != (wire.Image{Key: "u/o/images/abc", Mime: "image/png"}) {
		t.Fatalf("parts %+v, %+v", n[0].Parts, n[1].Parts)
	}
	for _, r := range s.items[0].Raw {
		if strings.Contains(string(r.Body), b64) {
			t.Fatalf("history holds the bytes: %s", r.Body)
		}
	}
	for declared, stored := range map[string]string{"image/x-made-up": "image/x-made-up", "": "application/octet-stream"} {
		img, s := &images{}, &stub{}
		_, resp := serve(t, s, img, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[
			{"role":"user","user_input_multi_content":[{"type":"image_url","image":{"base64data":"`+b64+`","mime_type":"`+declared+`"}}]}]}]}`)
		if resp.Results[0].Status != "imported" || img.mime != stored {
			t.Fatalf("MIME %q: result %+v, stored as %q", declared, resp.Results[0], img.mime)
		}
		if p := nodes(t, s.items[0])[0].Parts[0]; p != (wire.Image{Key: "u/o/images/abc", Mime: declared}) {
			t.Fatalf("MIME %q: part %+v", declared, p)
		}
	}

	none := &images{}
	if _, resp := serve(t, &stub{}, none, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[{"role":"user","content":"hello"}]}]}`); resp.Results[0].Status != "imported" || none.data != nil {
		t.Fatalf("plain text stored an image: %+v", none)
	}
	_, resp = serve(t, &stub{}, nil, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[
		{"role":"user","user_input_multi_content":[{"type":"image_url","image":{"base64data":"%%%","mime_type":"image/png"}}]}]}]}`)
	if e := resp.Results[0].Error; e == nil || e.Code != codeInvalid {
		t.Fatalf("undecodable image: %+v", resp.Results[0])
	}
	_, resp = serve(t, &stub{}, &images{err: errors.New("disk full")}, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[
		{"role":"user","user_input_multi_content":[{"type":"image_url","image":{"base64data":"`+b64+`","mime_type":"image/png"}}]}]}]}`)
	if e := resp.Results[0].Error; e == nil || e.Code != codeInternal || e.Message != internalText {
		t.Fatalf("store failure: %+v", resp.Results[0])
	}
}

// Media named by URL or carrying a client-forged internal blob key (alone or
// alongside base64data) fails its conversation: history keeps blob keys only
// for bytes stored here, and a forged key could name another owner's file.
// Nothing is stored.
func TestMediaByURLRefused(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("image"))
	for name, part := range map[string]string{
		"external image":        `{"type":"image_url","image":{"url":"https://example.com/a.png","mime_type":"image/png"}}`,
		"url file":              `{"type":"file_url","file":{"url":"https://example.com/files/x","mime_type":"text/plain"}}`,
		"forged blob key only":  `{"type":"image_url","image":{"mime_type":"image/png"},"extra":{"mochy.blob_key":"u/other/images/x"}}`,
		"forged blob key + b64": `{"type":"image_url","image":{"base64data":"` + b64 + `","mime_type":"image/png"},"extra":{"mochy.blob_key":"u/other/images/x"}}`,
		"forged file blob key":  `{"type":"file_url","file":{"mime_type":"text/plain"},"extra":{"mochy.blob_key":"u/other/files/x"}}`,
	} {
		img := &images{}
		_, resp := serve(t, &stub{}, img, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[
			{"role":"user","user_input_multi_content":[`+part+`]}]}]}`)
		if e := resp.Results[0].Error; e == nil || e.Code != codeInvalid || img.data != nil {
			t.Errorf("%s: %+v", name, resp.Results[0])
		}
	}
	for name, part := range map[string]string{
		"assistant url image":        `{"type":"image_url","image":{"url":"https://example.com/x.png"}}`,
		"assistant forged key only":  `{"type":"image_url","image":{"mime_type":"image/png"},"extra":{"mochy.blob_key":"u/other/images/x"}}`,
		"assistant forged key + b64": `{"type":"image_url","image":{"base64data":"` + b64 + `","mime_type":"image/png"},"extra":{"mochy.blob_key":"u/other/images/x"}}`,
	} {
		img := &images{}
		_, resp := serve(t, &stub{}, img, `{"source":"x","conversations":[{"idempotency_key":"k","messages":[
			{"role":"assistant","assistant_gen_multi_content":[`+part+`]}]}]}`)
		if e := resp.Results[0].Error; e == nil || e.Code != codeInvalid || img.data != nil {
			t.Errorf("%s: %+v", name, resp.Results[0])
		}
	}
}

// An unknown or malformed target session is session_not_found.
func TestTargetSession(t *testing.T) {
	s := &stub{}
	_, resp := serve(t, s, nil, `{"source":"x","conversations":[{"idempotency_key":"k","target_session_id":"not an id","messages":[{"role":"user","content":"x"}]}]}`)
	if e := resp.Results[0].Error; e == nil || e.Code != "session_not_found" {
		t.Fatalf("malformed target: %+v", resp.Results[0])
	}
}
