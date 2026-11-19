package scenario

import "net/http"

// Preferences is S14: the preferences and their stream, two switches
// turned on (one frame each), a misspelt field, a body that is not an
// object, and a method the route does not take.
func Preferences() Scenario {
	put := func(name string, body any) HTTP {
		return HTTP{Name: name, Proc: "A", Method: http.MethodPut, Path: "/v1/preferences", Body: body}
	}
	return Scenario{
		Name: "s14-preferences",
		Assets: []string{"03-business-tests-conversation row 53", "03-business-tests-conversation row 54",
			"03-business-tests-conversation row 55", "MP-21 port tests"},
		Steps: []Step{
			StartServer{Proc: "A"},
			get("initial", "A", "/v1/preferences"),
			OpenSSE{Stream: "prefs", Proc: "A", Path: "/v1/preferences/events"},
			// Preference frames carry no type: the k-th frame is the k-th of type "".
			WaitFor{Stream: "prefs", N: 1, Timeout: 20 * sec},
			put("memory on", map[string]any{"memory_enabled": true}),
			WaitFor{Stream: "prefs", N: 2, Timeout: 20 * sec},
			put("experience on", map[string]any{"experience_improvement_enabled": true}),
			WaitFor{Stream: "prefs", N: 3, Timeout: 20 * sec},
			put("misspelt", map[string]any{"memory_enabeld": true}),
			put("not json", "not json"),
			HTTP{Name: "post", Proc: "A", Method: http.MethodPost, Path: "/v1/preferences"},
			get("final", "A", "/v1/preferences"),
			CloseStream{Stream: "prefs"},
		},
	}
}
