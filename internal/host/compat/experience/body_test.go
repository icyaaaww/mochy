package experience

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The old turn upload read at most 20 MiB and an annotation 64 KiB; the sizes
// are written out so that a changed bound fails here.
func TestExperienceBodyCaps(t *testing.T) {
	raw, err := json.Marshal(turn(clientEvent("a", "ui_action", consentStart.Add(time.Minute))))
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct {
		method, path, body string
		cap                int
	}{
		{http.MethodPut, "/v1/experience/turns/" + turnID, string(raw), 20 << 20},
		{http.MethodPatch, "/v1/experience/recordings/r1", `{"name":"a","notes":"b"}`, 64 << 10},
	} {
		t.Run(route.method, func(t *testing.T) {
			for _, n := range []int{route.cap, route.cap + 1} {
				store := &fakeStore{annotate: map[string]string{"r1": ""}}
				h := uploadHandler(store, optedInThenOut)
				rec := serve(h.mux(), route.method, route.path, strings.Repeat(" ", n-len(route.body))+route.body, "alice", true)
				want := http.StatusOK
				if n > route.cap {
					want = http.StatusBadRequest
				}
				if rec.Code != want {
					t.Fatalf("%d bytes: %d %s", n, rec.Code, rec.Body)
				}
				if n > route.cap && (len(store.puts) != 0 || store.annotate["r1"] != "") {
					t.Fatal("rejected body reached storage")
				}
			}
		})
	}
}
