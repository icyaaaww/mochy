package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// ModelsProviders is S16: the model catalog and the user's providers with
// their bindings, as the old settings page drives them (field names from
// old internal/api/provider_mgmt_dto.go and fe src/features/provider/api),
// a chat routed through a binding, and both resets.
func ModelsProviders() Scenario {
	req := func(name, method, path string, body any) HTTP {
		return HTTP{Name: name, Proc: "A", Method: method, Path: path, Body: body}
	}
	binding := "/v1/providers/p-two/bindings"
	chat := plainChat("run-s16", "route me "+fakeup.Marker("prov"))
	chat["forwardedProps"].(map[string]any)["model"] = "m-two"
	return Scenario{
		Name: "s16-models-providers",
		Assets: []string{"code:model#74", "memory-1#62", "03-business-tests-model row 49", "03-business-tests-model row 59",
			"03-business-tests-model row 64", "03-business-tests-model row 69", "03-business-tests-model row 71",
			"03-business-tests-model row 72", "03-business-tests-model row 73", "03-business-tests-model row 80"},
		Upstream: map[string][]fakeup.Reply{
			"prov": append([]fakeup.Reply{text("routed answer")}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			HTTP{Name: "models", Proc: "A", Method: http.MethodGet, Path: "/v1/models", Save: map[string]string{"seeded": "*.id"}},
			get("providers", "A", "/v1/providers"),
			get("formats", "A", "/v1/request-formats"),
			req("create model", http.MethodPost, "/v1/models", map[string]any{"id": "m-two", "name": "Model Two", "context_window": 32000}),
			req("create model again", http.MethodPost, "/v1/models", map[string]any{"id": "m-two", "name": "Model Two", "context_window": 32000}),
			req("create model without id", http.MethodPost, "/v1/models", map[string]any{"name": "x"}),
			req("create model negative window", http.MethodPost, "/v1/models", map[string]any{"id": "m3", "name": "n", "context_window": -1}),
			req("rename model", http.MethodPut, "/v1/models/m-two", map[string]any{"name": "Model Two B"}),
			req("clear window", http.MethodPut, "/v1/models/m-two", map[string]any{"context_window": 0}),
			HTTP{Name: "models after", Proc: "A", Method: http.MethodGet, Path: "/v1/models", Save: map[string]string{"all": "*.id"}},
			req("reorder models", http.MethodPost, "/v1/models/reorder", map[string]any{"ids": JSON("all")}),
			req("reorder models missing one", http.MethodPost, "/v1/models/reorder", map[string]any{"ids": JSON("seeded")}),
			req("create provider", http.MethodPost, "/v1/providers", map[string]any{"id": "p-two", "name": "Provider Two",
				"base_url": "{{upstream}}", "supported_formats": []any{"openai"}, "api_key": "k2"}),
			req("clear key", http.MethodPut, "/v1/providers/p-two", map[string]any{"api_key": ""}),
			req("keep key", http.MethodPut, "/v1/providers/p-two", map[string]any{"name": "Provider Two B"}),
			// The old resolver skips a provider without a key, so the chat
			// below needs one back.
			req("restore key", http.MethodPut, "/v1/providers/p-two", map[string]any{"api_key": "k3"}),
			req("bind up-a", http.MethodPost, binding, map[string]any{"model_id": "m-two", "override_api_id": "up-a"}),
			req("bind up-b", http.MethodPost, binding, map[string]any{"model_id": "m-two", "override_api_id": "up-b"}),
			req("binding formats", http.MethodPut, binding+"/m-two?override_api_id=up-b", map[string]any{"supported_formats": []any{"openai"}}),
			req("unbind up-a", http.MethodDelete, binding+"/m-two?override_api_id=up-a", nil),
			HTTP{Name: "providers after", Proc: "A", Method: http.MethodGet, Path: "/v1/providers", Save: map[string]string{"providers": "*.id"}},
			req("reorder providers", http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": JSON("providers")}),
			get("route", "A", "/v1/models/m-two/route"),
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: chat},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			req("delete provider", http.MethodDelete, "/v1/providers/p-two", nil),
			get("providers after delete", "A", "/v1/providers"),
			get("route after delete", "A", "/v1/models/m-two/route"),
			req("reset providers", http.MethodPost, "/v1/providers/reset", nil),
			req("reset models", http.MethodPost, "/v1/models/reset", nil),
			get("providers after reset", "A", "/v1/providers"),
			get("models after reset", "A", "/v1/models"),
		},
	}
}
