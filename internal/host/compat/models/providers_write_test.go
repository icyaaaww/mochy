package models

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// writes is one owner's channels behind the write routes; it records what
// the handlers ask of it.
type writes struct {
	channels
	view     modelapp.ChannelView
	reserved []string
	created  []modelapp.CreateChannelInput
	updated  []modelapp.UpdateChannelInput
}

func (w *writes) Create(_ context.Context, in modelapp.CreateChannelInput) (modelapp.ChannelView, error) {
	if err := domain.ValidateRoutingOverrides(in.RoutingOverrides); err != nil {
		return modelapp.ChannelView{}, err
	}
	w.created = append(w.created, in)
	w.view = modelapp.ChannelView{ID: "ch_new", Key: in.ClientKey, Scope: in.Scope, Name: in.Name,
		BaseURL: in.BaseURL, Format: in.Format, Formats: in.Formats, Location: in.Location,
		State: domain.StateEnabled, Endpoints: domain.Endpoints{}, RoutingOverrides: in.RoutingOverrides}
	return w.view, nil
}

func (w *writes) Update(_ context.Context, in modelapp.UpdateChannelInput) (modelapp.ChannelView, error) {
	w.updated = append(w.updated, in)
	if in.Name != nil {
		w.view.Name = *in.Name
	}
	return w.view, nil
}

func (w *writes) List(context.Context, domain.Scope) ([]modelapp.ChannelView, error) {
	return []modelapp.ChannelView{w.view}, nil
}

// writeSettings reserves the deployment's managed:ds and serves only the
// owner's p channel.
type writeSettings struct {
	settings
	w *writes
}

func (s *writeSettings) Reserved(key string) bool {
	s.w.reserved = append(s.w.reserved, key)
	return key == "managed:ds"
}

func (s *writeSettings) ChannelByKey(_ context.Context, _ kernel.OwnerID, key string) (modelapp.ChannelView, error) {
	if key != s.w.view.Key {
		return modelapp.ChannelView{}, modelapp.ErrNotFound
	}
	return s.w.view, nil
}

func (s *writeSettings) ChannelOrder(context.Context, kernel.OwnerID) ([]string, error) {
	return []string{s.w.view.Key}, nil
}

// writeAPI serves the provider routes over writes, whose p is alice's.
func writeAPI(t *testing.T) (*writes, func(method, path string, body any) (int, string)) {
	t.Helper()
	w := &writes{view: modelapp.ChannelView{ID: "ch_p", Key: "p", Scope: domain.OwnerScope("alice"), Name: "p",
		BaseURL: "https://p.test/v1", Format: domain.FormatOpenAI, Formats: []domain.Format{domain.FormatOpenAI},
		State: domain.StateEnabled, Location: domain.Location{Kind: egressdomain.LocationServer}, Endpoints: domain.Endpoints{}}}
	d := &deps{catalog: noCatalog{}, channels: w, settings: &writeSettings{w: w},
		officialModel: set(nil), log: slog.New(slog.DiscardHandler)}
	mux := http.NewServeMux()
	d.register(mux)
	send := func(method, path string, body any) (int, string) {
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: "alice"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	return w, send
}

// A user's provider cannot take the deployment channel's client key: the
// namespaced id is refused, the bare config id is allowed, and no write
// can address or rename a provider onto the reserved key.
func TestUserChannelCannotTakeOfficialKey(t *testing.T) {
	t.Run("create refuses the namespaced id", func(t *testing.T) {
		w, send := writeAPI(t)
		code, body := send(http.MethodPost, "/v1/providers", map[string]any{
			"id": "managed:ds", "name": "ds", "base_url": "https://ds.test/v1",
		})
		if code != http.StatusConflict || body != `{"error":"id is taken by an official channel"}` {
			t.Fatalf("create = %d %s, want 409", code, body)
		}
		if len(w.created) != 0 {
			t.Fatalf("created %+v on the reserved id", w.created)
		}
	})

	t.Run("create allows the bare config id", func(t *testing.T) {
		w, send := writeAPI(t)
		code, body := send(http.MethodPost, "/v1/providers", map[string]any{
			"id": "ds", "name": "ds", "base_url": "https://ds.test/v1",
		})
		if code != http.StatusCreated || !strings.Contains(body, `"id":"ds"`) {
			t.Fatalf("create = %d %s, want 201 ds", code, body)
		}
		if len(w.created) != 1 || w.created[0].ClientKey != "ds" {
			t.Fatalf("created %+v, want the bare key", w.created)
		}
	})

	t.Run("update cannot address the reserved key", func(t *testing.T) {
		w, send := writeAPI(t)
		code, body := send(http.MethodPut, "/v1/providers/managed:ds", map[string]any{"name": "renamed"})
		if code != http.StatusNotFound || body != `{"error":"provider not found"}` {
			t.Fatalf("update = %d %s, want 404", code, body)
		}
		if len(w.updated) != 0 {
			t.Fatalf("updated %+v through the reserved key", w.updated)
		}
	})

	t.Run("update body id cannot rename onto the reserved key", func(t *testing.T) {
		w, send := writeAPI(t)
		code, body := send(http.MethodPut, "/v1/providers/p", map[string]any{"id": "managed:ds", "name": "later"})
		if code != http.StatusOK || !strings.Contains(body, `"id":"p"`) {
			t.Fatalf("update = %d %s, want 200 p", code, body)
		}
		if len(w.updated) != 1 || w.updated[0].Name == nil || *w.updated[0].Name != "later" || w.view.Key != "p" {
			t.Fatalf("updated %+v, key %q, want the name only", w.updated, w.view.Key)
		}
		if len(w.reserved) != 0 {
			t.Fatalf("reserved consulted for an update body id: %v", w.reserved)
		}
	})
}
