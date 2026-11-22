package httpapi

import (
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type modelRoutes struct {
	catalog *app.Catalog
	router  *app.Router
}

func (h modelRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /models", handle(userScope, h.list))
	mux.Handle("GET /models/{id}/route-preview", handle(userScope, h.preview))
	mux.Handle("GET /models/{id}/capabilities", handle(userScope, h.capabilities))
	mux.Handle("GET /request-formats", handle(userScope, h.formats))
}

type formatsJSON struct {
	Formats []domain.Format `json:"formats"`
}

// formats is the old GET /v1/request-formats list.
func (h modelRoutes) formats(*http.Request, caller) (int, any, error) {
	return http.StatusOK, formatsJSON{Formats: domain.SupportedFormats()}, nil
}

type modelEntryJSON struct {
	ID        domain.ModelID `json:"id"`
	Scope     string         `json:"scope"`
	Name      string         `json:"name"`
	Caps      capsJSON       `json:"capabilities"`
	Available bool           `json:"available"`
}

func (h modelRoutes) list(r *http.Request, c caller) (int, any, error) {
	es, err := h.catalog.List(r.Context(), c.owner)
	if err != nil {
		return 0, nil, err
	}
	out := make([]modelEntryJSON, len(es))
	for i, e := range es {
		out[i] = modelEntryJSON{ID: e.ID, Scope: scopeName(e.Scope), Name: e.Name, Caps: capsOf(e.Caps), Available: e.Available}
	}
	return http.StatusOK, out, nil
}

type candidateJSON struct {
	Channel  domain.ChannelID `json:"channel"`
	Upstream string           `json:"upstream"`
	Format   domain.Format    `json:"format,omitempty"`
	Location locationJSON     `json:"location"`
}

type skippedJSON struct {
	Channel domain.ChannelID  `json:"channel"`
	Reason  domain.SkipReason `json:"reason"`
}

type hopJSON struct {
	Channel           domain.ChannelID  `json:"channel"`
	Key               string            `json:"key"`
	Name              string            `json:"name"`
	Upstream          string            `json:"upstream"`
	Location          locationJSON      `json:"location"`
	Available         bool              `json:"available"`
	Reason            domain.SkipReason `json:"reason,omitempty"`
	Sticky            bool              `json:"sticky,omitempty"`
	StickyExpiresInMs int64             `json:"sticky_expires_in_ms,omitempty"`
}

type previewJSON struct {
	Candidates []candidateJSON      `json:"candidates"`
	Skipped    []skippedJSON        `json:"skipped"`
	Hops       []hopJSON            `json:"hops"`
	Thinking   kernel.ThinkingLevel `json:"thinking"`
}

// preview takes optional ?branch= and ?thinking= (empty: the model default).
func (h modelRoutes) preview(r *http.Request, c caller) (int, any, error) {
	q := r.URL.Query()
	p, err := h.router.Preview(r.Context(), c.owner, modelID(r), kernel.BranchID(q.Get("branch")), kernel.ThinkingLevel(q.Get("thinking")))
	if err != nil {
		return 0, nil, err
	}
	out := previewJSON{Candidates: []candidateJSON{}, Skipped: []skippedJSON{}, Hops: []hopJSON{}, Thinking: p.Thinking}
	for _, hp := range p.Hops {
		out.Hops = append(out.Hops, hopJSON{Channel: hp.Channel, Key: hp.Key, Name: hp.Name, Upstream: hp.Upstream,
			Location: locationJSON{Kind: hp.Location.Kind, Machine: hp.Location.Machine}, Available: hp.Available,
			Reason: hp.Reason, Sticky: hp.Sticky, StickyExpiresInMs: hp.StickyExpiresInMs})
	}
	for _, cd := range p.Candidates {
		out.Candidates = append(out.Candidates, candidateJSON{Channel: cd.Channel, Upstream: cd.Upstream,
			Format: cd.Format, Location: locationJSON{Kind: cd.Location.Kind, Machine: cd.Location.Machine}})
	}
	for _, s := range p.Skipped {
		out.Skipped = append(out.Skipped, skippedJSON{Channel: s.Channel, Reason: s.Reason})
	}
	return http.StatusOK, out, nil
}

func (h modelRoutes) capabilities(r *http.Request, c caller) (int, any, error) {
	cp, err := h.catalog.Capabilities(r.Context(), c.owner, modelID(r))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, capsJSON{In: cp.In, Out: cp.Out, ThinkingLevels: cp.Thinking.Levels,
		ThinkingDefault: cp.Thinking.Default, ContextWindow: cp.ContextWindow, MaxOutput: cp.MaxOutput}, nil
}

type adminRoutes struct {
	keyring *app.KeyringCheck
}

func (h adminRoutes) register(mux *http.ServeMux) {
	mux.Handle("POST /admin/keyring-check", handle(adminScope, h.checkKeyring))
}

type keyringJSON struct {
	OK         bool           `json:"ok"`
	Checked    int            `json:"checked"`
	Unreadable map[string]int `json:"unreadable"`
}

// checkKeyring reports a keyring mismatch as a result, not an error.
func (h adminRoutes) checkKeyring(r *http.Request, _ caller) (int, any, error) {
	rep, err := h.keyring.Run(r.Context())
	if err != nil && !errors.Is(err, app.ErrKeyringMismatch) {
		return 0, nil, err
	}
	return http.StatusOK, keyringJSON{OK: err == nil, Checked: rep.Checked, Unreadable: rep.Unreadable}, nil
}
