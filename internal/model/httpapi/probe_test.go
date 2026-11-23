package httpapi

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

func TestRemoteNilGatesProbeAndBalanceRoutes(t *testing.T) {
	f := newFakes()
	s := f.services
	s.Remote = nil
	h := newTestMux(s)

	cases := []struct {
		method, path, body string
		who                *kernel.Principal
		want               int
	}{
		// /channels/{id} exists for PATCH/DELETE, so an unregistered POST /channels/probe yields 405 (never nil-deref).
		{"POST", "/channels/probe", `{"base_url":"https://api.example.com"}`, alice, http.StatusMethodNotAllowed},
		{"GET", "/channels/ch_1/remote-models", "", alice, http.StatusNotFound},
		{"GET", "/channels/ch_1/balance", "", alice, http.StatusNotFound},
		{"GET", "/admin/channels/ch_1/remote-models", "", admin, http.StatusNotFound},
		{"GET", "/admin/channels/ch_1/balance", "", admin, http.StatusNotFound},
	}
	for _, tc := range cases {
		w := do(t, h, tc.who, tc.method, tc.path, tc.body)
		if w.Code != tc.want {
			t.Errorf("%s %s with Remote=nil: got %d %s, want %d", tc.method, tc.path, w.Code, w.Body, tc.want)
		}
	}
}

func TestUnplacedChannelPositionStartsAfterOrder(t *testing.T) {
	scope := domain.OwnerScope("own_alice")
	vs := []app.ChannelView{
		{ID: "ch_1", Scope: scope, Key: "k1", Name: "One", BaseURL: "https://one.example", Format: domain.FormatOpenAI},
		{ID: "ch_2", Scope: scope, Key: "k2", Name: "Two", BaseURL: "https://two.example", Format: domain.FormatOpenAI},
		{ID: "ch_3", Scope: scope, Key: "k3", Name: "Three", BaseURL: "https://three.example", Format: domain.FormatOpenAI},
	}
	// Official channel sits at 0, k1 sits at 1; unplaced k2/k3 must start at len(order)=2.
	got := placeChannels(vs, []string{"managed:official", "k1"}, nil)
	if len(got) != 3 ||
		got[0].Key != "k1" || got[0].Position != 1 ||
		got[1].Key != "k2" || got[1].Position != 2 ||
		got[2].Key != "k3" || got[2].Position != 3 {
		t.Fatalf("channels = %+v, want k1@1, k2@2, k3@3", got)
	}
}

func TestNativeStrictInputsRejectLegacyAliasesAndDeadFields(t *testing.T) {
	f := newFakes()
	scope := domain.OwnerScope("own_alice")
	f.seedChannel(t, scope, "ch_1", 1, domain.StateEnabled)
	f.seedModel("mdl_1", scope, 1)
	h := f.handler()

	cases := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"probe rejects dead client_executor_id", "POST", "/channels/probe",
			`{"base_url":"https://api.example.com/v1","client_executor_id":"ex1"}`, http.StatusBadRequest, "bad_request"},
		{"channel create rejects legacy alias", "POST", "/channels",
			`{"name":"n","base_url":"https://api.example.com/v1","formats":["openai-response"],"location":{"kind":"server"},"no_key":true}`, http.StatusBadRequest, "invalid_format"},
		{"channel create rejects disabled alias", "POST", "/channels",
			`{"name":"n","base_url":"https://api.example.com/v1","formats":["openai"],"location":{"kind":"server"},"no_key":true,"disabled":true}`, http.StatusBadRequest, "bad_request"},
		{"channel patch rejects base_url alias", "PATCH", "/channels/ch_1",
			`{"version":1,"base_url":"https://new.example.com/v1"}`, http.StatusBadRequest, "bad_request"},
		{"probe draft rejects legacy alias", "POST", "/channels/probe",
			`{"base_url":"https://api.example.com/v1","formats":["openai-response"],"location":{"kind":"server"}}`, http.StatusBadRequest, "invalid_format"},
		{"bind rejects legacy alias", "POST", "/catalog/mdl_1/bind",
			`{"version":1,"channel":"ch_1","upstream":"u","formats":["openai-response"]}`, http.StatusBadRequest, "invalid_format"},
		{"unlinked rejects legacy alias", "POST", "/channels/ch_1/unlinked",
			`{"version":1,"upstream":"u","formats":["openai-response"]}`, http.StatusBadRequest, "invalid_format"},
		{"priority rejects legacy key field", "PATCH", "/catalog/mdl_1",
			`{"version":1,"priority":{"enabled":true,"order":[{"key":"ch_1","upstream":"u"}]}}`, http.StatusBadRequest, "bad_request"},
	}
	for _, tc := range cases {
		w := do(t, h, alice, tc.method, tc.path, tc.body)
		if w.Code != tc.status || errorOf(t, w).Code != tc.code {
			t.Errorf("%s: got %d %s, want %d %s", tc.name, w.Code, w.Body, tc.status, tc.code)
		}
	}

	// PATCH with canonical endpoint omitting format preserves existing format.
	w := do(t, h, alice, "PATCH", "/channels/ch_1", `{"version":1,"endpoint":{"base_url":"https://updated.example.com/v1"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("patch endpoint without format = %d %s", w.Code, w.Body)
	}
	ch := jsonOf[channelJSON](t, w)
	if ch.BaseURL != "https://updated.example.com/v1" || ch.Format != domain.FormatOpenAI {
		t.Fatalf("patched channel = %+v", ch)
	}
}
