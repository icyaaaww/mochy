package drive

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/difftest/scenario"
)

func TestSelectorPathsTakeVariables(t *testing.T) {
	doc := decodeBody([]byte(`{"activities":{"tree_1":{"branches":[
		{"session_id":"s1","running":true},{"session_id":"s2","running":false}]}},
		"models":[{"id":"a"},{"id":"b"}],"messages":[{"id":41},{"id":42}]}`))
	vs := vars{"thread": "tree_1", "session": "s2"}
	tests := []struct {
		path string
		want string
		ok   bool
	}{
		{"activities.{{thread}}.branches[session_id={{session}}].running", "false", true},
		{"activities.{{thread}}.branches[session_id=s1].running", "true", true},
		{"activities.{{thread}}.branches[session_id=s9].running", "", false},
		{"models.*.id", `["a","b"]`, true},
		{"messages.*.id", `[41,42]`, true},
		{"messages.1.id", "42", true},
		{"activities.*.id", "", false},
	}
	for _, tt := range tests {
		got := vars{}
		for k, v := range vs {
			got[k] = v
		}
		got.save(doc, map[string]string{"out": tt.path})
		v, ok := got["out"]
		if ok != tt.ok || v != tt.want {
			t.Errorf("%s: %q %v, want %q %v", tt.path, v, ok, tt.want, tt.ok)
		}
	}
}

func TestJSONVariablesAreSentRaw(t *testing.T) {
	vs := vars{"user": "41", "ids": `["a","b"]`, "s": "x"}
	body := vs.expandAny(map[string]any{"parent": scenario.JSON("user"), "ids": scenario.JSON("ids"),
		"missing": scenario.JSON("none"), "text": "id {{s}}"})
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"ids":["a","b"],"missing":null,"parent":41,"text":"id x"}`; string(raw) != want {
		t.Errorf("%s, want %s", raw, want)
	}
}

func TestMultipartBodyCarriesTheFile(t *testing.T) {
	var got struct {
		field, name, ctype, data string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Error(err)
			return
		}
		part, err := multipart.NewReader(r.Body, params["boundary"]).NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		data, _ := io.ReadAll(part)
		got.field, got.name, got.ctype, got.data = part.FormName(), part.FileName(), part.Header.Get("Content-Type"), string(data)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	ct, raw, err := multipartBody(&scenario.Multipart{Field: "file", Filename: "a.png", ContentType: "image/png", Bytes: []byte("PNG")})
	if err != nil {
		t.Fatal(err)
	}
	status, _ := request(t.Context(), http.MethodPost, srv.URL, ct, raw, func(*http.Request) {})
	if status != http.StatusCreated || got.field != "file" || got.name != "a.png" || got.ctype != "image/png" || got.data != "PNG" {
		t.Errorf("status %d, got %+v", status, got)
	}
}
