package wire

import (
	"errors"
	"net/http"
	"testing"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// A channel whose key was sealed under another root key cannot serve, and
// that is all it costs: the process comes up, the startup check names the
// key id that does not open, and a run whose model lists that channel
// first goes on to the next one without sending a byte to the first (the
// old decrypt_failed fallback). Every later run does the same.
func TestUnreadableKeyStartsAndSkipsChannel(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		sealed, readable := fakeoai.New(t, fakeoai.Text("from the sealed channel")), fakeoai.New(t, fakeoai.Text("from the readable one"), fakeoai.Text("again"))
		other := newCompatProcPlan(t, db, Options{}, testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "root-other"))
		other.start()
		other.configure(sealed)

		p := newCompatProcPlan(t, db, Options{}, testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "root-serving"))
		p.agent, p.model = other.agent, other.model
		p.start()
		p.addChannel(readable, "second")

		for i, runID := range []string{"run-unreadable-1", "run-unreadable-2"} {
			fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.chat(runID, "", "go"))).rest()
			if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
				t.Fatalf("run %d ends %v: %v", i, end.ev, types(fs))
			}
			fb := customsOf(fs, "provider_fallback")
			if len(fb) != 1 || fb[0]["reason"] != "decrypt_failed" || fb[0]["to_provider_name"] != "second" {
				t.Fatalf("run %d provider_fallback %v", i, fb)
			}
			if len(sealed.Requests()) != 0 || len(readable.Requests()) != i+1 {
				t.Fatalf("run %d: the sealed channel saw %d requests, the readable one %d", i, len(sealed.Requests()), len(readable.Requests()))
			}
		}

		s, err := buildStack(t.Context(), db, mustKeys(t, "root-serving"), testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "root-serving"), catalogWith(nil), Options{}, "", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.Model.Keyring.Run(t.Context())
		want := mustKeys(t, "root-other").KeyID
		if !errors.Is(err, modelapp.ErrKeyringMismatch) || r.Checked != 2 || len(r.Unreadable) != 1 || r.Unreadable[want] != 1 {
			t.Fatalf("keyring report %+v, %v; want one channel under key id %s", r, err, want)
		}
	})
}
