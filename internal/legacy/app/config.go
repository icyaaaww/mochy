package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	ldomain "github.com/mochyai/mochy/internal/legacy/domain"
)

// replay sends the old frontend's requests for one owner to the old
// frontend's routes, in process: the model configuration is written the
// way the old frontend wrote it, by the one translation of the old
// protocol there is.
type replay struct {
	api    http.Handler
	p      kernel.Principal
	report *Report
}

func (r replay) do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var rd *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(identity.WithPrincipal(ctx, r.p), method, path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes(), nil
}

// must runs a request whose failure fails the owner's import.
func (r replay) must(ctx context.Context, method, path string, body any, ok ...int) ([]byte, error) {
	code, out, err := r.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(ok, code) {
		return nil, fmt.Errorf("legacy: %s %s: %d %s", method, path, code, out)
	}
	return out, nil
}

// try runs a request whose client refusal is a problem of the item alone:
// the new system refuses what it cannot hold (a channel on the browser, an
// unknown format), and the import goes on; a server error stops the import.
func (r replay) try(ctx context.Context, what, method, path string, body any, ok ...int) (bool, error) {
	code, out, err := r.do(ctx, method, path, body)
	if err != nil {
		return false, err
	}
	if !slices.Contains(ok, code) {
		if code >= http.StatusInternalServerError {
			return false, fmt.Errorf("legacy: %s %s: %d %s", method, path, code, bytes.TrimSpace(out))
		}
		r.report.problem(r.p.Subject, what, fmt.Sprintf("%s %s: %d %s", method, path, code, bytes.TrimSpace(out)))
		return false, nil
	}
	return true, nil
}

type keyed struct {
	ID string `json:"id"`
}

// channels writes the owner's providers, catalog, bindings and orders as
// the old rows hold them. An owner who never wrote a provider or a model
// was served the configuration's defaults, which the new system serves
// too; once one exists, the rows are the whole list.
func (r replay) channels(ctx context.Context, key []byte, c Channels) error {
	if len(c.Providers) > 0 {
		if err := r.providers(ctx, key, c.Providers); err != nil {
			return err
		}
	}
	if c.Catalog != nil {
		if err := r.catalog(ctx, c.Catalog); err != nil {
			return err
		}
	}
	for _, b := range c.Bindings {
		body := map[string]any{"model_id": b.Model, "override_api_id": b.Override, "supported_formats": b.Formats}
		if _, err := r.try(ctx, "binding "+b.Provider+"/"+b.Model, http.MethodPost, "/v1/providers/"+b.Provider+"/bindings", body,
			http.StatusCreated, http.StatusConflict); err != nil {
			return err
		}
	}
	if len(c.Providers) == 0 && len(c.Positions) == 0 {
		return nil
	}
	return r.providerOrder(ctx, c)
}

func (r replay) providers(ctx context.Context, key []byte, ps []Provider) error {
	out, err := r.must(ctx, http.MethodGet, "/v1/providers", nil, http.StatusOK)
	if err != nil {
		return err
	}
	var seeded []keyed
	if err := json.Unmarshal(out, &seeded); err != nil {
		return fmt.Errorf("legacy: provider list: %w", err)
	}
	for _, s := range seeded {
		if _, err := r.must(ctx, http.MethodDelete, "/v1/providers/"+s.ID, nil, http.StatusOK, http.StatusNoContent, http.StatusNotFound); err != nil {
			return err
		}
	}
	for _, p := range ps {
		// Pairings are not imported, so no old computer is here: a
		// machine channel is written with none chosen, keeping its key,
		// models and place until the owner picks the computer paired
		// again.
		body := map[string]any{"id": p.ID, "name": p.Name, "enabled": p.Enabled, "execution_mode": p.ExecutionMode,
			"inline_images": p.InlineImages, "base_url": p.BaseURL, "supported_formats": p.Formats, "endpoints": p.Endpoints}
		if p.SealedKey != nil {
			plain, err := ldomain.Decrypt(key, p.SealedKey)
			if err != nil {
				r.report.problem(r.p.Subject, "provider "+p.ID, err.Error())
			} else {
				body["api_key"] = plain
				r.report.Keys++
			}
		}
		ok, err := r.try(ctx, "provider "+p.ID, http.MethodPost, "/v1/providers", body, http.StatusCreated)
		if err != nil {
			return err
		}
		if ok {
			r.report.Providers++
			if p.ExecutionMode == "machine" {
				r.report.Unbound++
			}
		}
	}
	return nil
}

func (r replay) catalog(ctx context.Context, raw json.RawMessage) error {
	var models []json.RawMessage
	if err := json.Unmarshal(raw, &models); err != nil {
		return fmt.Errorf("legacy: user_model_catalogs: %w", err)
	}
	if len(models) == 0 {
		return nil
	}
	out, err := r.must(ctx, http.MethodGet, "/v1/models", nil, http.StatusOK)
	if err != nil {
		return err
	}
	var current []keyed
	if err := json.Unmarshal(out, &current); err != nil {
		return fmt.Errorf("legacy: model list: %w", err)
	}
	want := map[string]bool{}
	var order []string
	for _, m := range models {
		var k keyed
		if err := json.Unmarshal(m, &k); err != nil {
			return fmt.Errorf("legacy: catalog model: %w", err)
		}
		want[k.ID] = true
		order = append(order, k.ID)
	}
	for _, m := range current {
		if !want[m.ID] {
			if _, err := r.must(ctx, http.MethodDelete, "/v1/models/"+m.ID, nil, http.StatusOK, http.StatusNoContent, http.StatusNotFound); err != nil {
				return err
			}
		}
	}
	have := map[string]bool{}
	for _, m := range current {
		have[m.ID] = true
	}
	var placed []string
	for i, m := range models {
		id := order[i]
		method, path, ok := http.MethodPost, "/v1/models", []int{http.StatusCreated}
		if have[id] {
			method, path, ok = http.MethodPut, "/v1/models/"+id, []int{http.StatusOK}
		}
		done, err := r.try(ctx, "model "+id, method, path, json.RawMessage(m), ok...)
		if err != nil {
			return err
		}
		if done {
			placed = append(placed, id)
			r.report.Models++
		}
	}
	_, err = r.try(ctx, "model order", http.MethodPost, "/v1/models/reorder", map[string]any{"ids": placed}, http.StatusOK, http.StatusNoContent)
	return err
}

// providerOrder places the owner's providers and the deployment's
// channels (listed apart, at /v1/providers/official) by their old
// positions.
func (r replay) providerOrder(ctx context.Context, c Channels) error {
	type placed struct {
		id  string
		pos int64
	}
	var all []placed
	for _, p := range c.Providers {
		all = append(all, placed{p.ID, p.Position})
	}
	for _, p := range c.Positions {
		all = append(all, placed{p.Provider, p.Position})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].pos < all[j].pos })
	out, err := r.must(ctx, http.MethodGet, "/v1/providers", nil, http.StatusOK)
	if err != nil {
		return err
	}
	var now []keyed
	if err := json.Unmarshal(out, &now); err != nil {
		return fmt.Errorf("legacy: provider list: %w", err)
	}
	listed := map[string]bool{}
	for _, p := range now {
		listed[p.ID] = true
	}
	// The deployment's channels are not in the providers list; their
	// place is in the same order (old user_channel_positions).
	out, err = r.must(ctx, http.MethodGet, "/v1/providers/official", nil, http.StatusOK)
	if err != nil {
		return err
	}
	var official struct {
		Channels []keyed `json:"channels"`
	}
	if err := json.Unmarshal(out, &official); err != nil {
		return fmt.Errorf("legacy: official channels: %w", err)
	}
	for _, p := range official.Channels {
		listed[p.ID] = true
	}
	var ids []string
	for _, p := range all {
		if listed[p.id] && !slices.Contains(ids, p.id) {
			ids = append(ids, p.id)
		}
	}
	_, err = r.try(ctx, "provider order", http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": ids}, http.StatusOK, http.StatusNoContent)
	return err
}

// preferences writes the old switches; no row was all off.
func (r replay) preferences(ctx context.Context, raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var p struct {
		Experience *bool `json:"experience_improvement_enabled"`
		Memory     *bool `json:"memory_enabled"`
		Manual     *bool `json:"manual_channel_switch"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("legacy: user_preferences: %w", err)
	}
	body := map[string]any{}
	for k, v := range map[string]*bool{"experience_improvement_enabled": p.Experience, "memory_enabled": p.Memory,
		"manual_channel_switch": p.Manual} {
		if v != nil && *v {
			body[k] = true
		}
	}
	if len(body) == 0 {
		return nil
	}
	_, err := r.must(ctx, http.MethodPut, "/v1/preferences", body, http.StatusOK)
	return err
}
