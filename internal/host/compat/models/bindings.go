package models

import (
	"errors"
	"net/http"
	"slices"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

func invalidFormats(w http.ResponseWriter) {
	kit.JSON(w, http.StatusUnprocessableEntity, map[string]string{
		"error": "invalid_formats", "detail": "binding formats must be a subset of provider formats"})
}

func isInvalidBindingFormats(err error) bool {
	return errors.Is(err, domain.ErrBindingFormatsNotSubset) || errors.Is(err, domain.ErrInvalidFormat)
}

// addBinding binds a catalog model to the provider, under override_api_id
// when given; the same provider may serve a model under several upstream
// ids.
func (d *deps) addBinding(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	var b bindingOut
	if !decode(w, r, &b) {
		return
	}
	// An empty model_id keeps override_api_id on the channel without a
	// catalog model (main #154).
	if b.ModelID == "" && b.OverrideAPIID == "" {
		fail(w, http.StatusBadRequest, "model_id or override_api_id is required")
		return
	}
	c, ok := d.channel(w, r, owner, r.PathValue("providerId"))
	if !ok {
		return
	}
	set, err := domain.NewFormatSet(newFormats(b.SupportedFormats))
	if err == nil {
		err = d.bind(r, owner, c, b, set)
	}
	switch {
	case isInvalidBindingFormats(err):
		invalidFormats(w)
		return
	case errors.Is(err, domain.ErrDuplicateBinding):
		fail(w, http.StatusConflict, "binding already exists")
		return
	case err != nil:
		d.internal(w, r, err)
		return
	}
	if b.SupportedFormats == nil {
		b.SupportedFormats = []string{}
	}
	kit.JSON(w, http.StatusCreated, b)
}

// bind adds b to the provider c: on the catalog model it names, or, when
// it names none or one the catalog lacks, as the channel's own upstream id
// (old addBinding never checked the model). Each write wins over a
// concurrent writer.
func (d *deps) bind(r *http.Request, owner kernel.OwnerID, c modelapp.ChannelView, b bindingOut, set domain.FormatSet) error {
	ctx := r.Context()
	var m modelapp.ModelView
	err := modelapp.ErrNotFound
	if b.ModelID != "" && !d.officialModel[b.ModelID] {
		m, err = d.settings.ModelByKey(ctx, owner, b.ModelID)
	}
	switch {
	case err == nil:
		ref := domain.ModelBinding{Channel: c.ID, Upstream: upstreamOf(b.ModelID, b.OverrideAPIID), Formats: set}
		return lastWins(m, d.modelNow(ctx, owner, b.ModelID), func(m modelapp.ModelView) error {
			_, err := d.catalog.BindUpstream(ctx, m.Scope, m.ID, m.Version, ref)
			return err
		})
	case err != nil && !errors.Is(err, modelapp.ErrNotFound):
		return err
	}
	u := domain.UnlinkedBinding{Upstream: upstreamOf(b.ModelID, b.OverrideAPIID), Formats: set}
	return lastWins(c, d.channelNow(ctx, owner, c.Key), func(c modelapp.ChannelView) error {
		_, err := d.channels.AddUnlinked(ctx, c.Scope, c.ID, c.Version, u)
		return err
	})
}

// binding resolves the path's binding; ok is false once the old 404 or a
// 500 is written.
func (d *deps) binding(w http.ResponseWriter, r *http.Request) (modelapp.ChannelView, modelapp.ModelView, domain.ModelBinding, bool) {
	owner, ok := d.owner(w, r)
	if !ok {
		return modelapp.ChannelView{}, modelapp.ModelView{}, domain.ModelBinding{}, false
	}
	c, ok := d.channel(w, r, owner, r.PathValue("providerId"))
	if !ok {
		return c, modelapp.ModelView{}, domain.ModelBinding{}, false
	}
	key := r.PathValue("modelId")
	m, err := d.settings.ModelByKey(r.Context(), owner, key)
	if err != nil && !errors.Is(err, modelapp.ErrNotFound) {
		d.internal(w, r, err)
		return c, m, domain.ModelBinding{}, false
	}
	ref := domain.BindingRef{Channel: c.ID, Upstream: upstreamOf(key, r.URL.Query().Get("override_api_id"))}
	if i := slices.IndexFunc(m.Bindings, func(b domain.ModelBinding) bool { return b.Ref() == ref }); err == nil && i >= 0 {
		return c, m, m.Bindings[i], true
	}
	fail(w, http.StatusNotFound, "binding not found")
	return c, m, domain.ModelBinding{}, false
}

// updateBinding sets the binding's formats; only formats are mutable.
func (d *deps) updateBinding(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SupportedFormats []string `json:"supported_formats"`
	}
	if !decode(w, r, &body) {
		return
	}
	_, m, b, ok := d.binding(w, r)
	if !ok {
		return
	}
	if body.SupportedFormats != nil {
		fs := newFormats(body.SupportedFormats)
		err := lastWins(m, d.modelNow(r.Context(), m.Scope.Owner(), m.Key), func(m modelapp.ModelView) error {
			_, err := d.catalog.SetBindingFormats(r.Context(), m.Scope, m.ID, m.Version, b.Ref(), fs)
			return err
		})
		switch {
		case isInvalidBindingFormats(err):
			invalidFormats(w)
			return
		case errors.Is(err, domain.ErrBindingNotFound), errors.Is(err, modelapp.ErrNotFound):
			fail(w, http.StatusNotFound, "binding not found")
			return
		case err != nil:
			d.internal(w, r, err)
			return
		}
		set, err := domain.NewFormatSet(fs)
		if err != nil {
			d.internal(w, r, err)
			return
		}
		b.Formats = set
	}
	kit.JSON(w, http.StatusOK, bindingOutOf(m.Key, b))
}

func (d *deps) deleteBinding(w http.ResponseWriter, r *http.Request) {
	_, m, b, ok := d.binding(w, r)
	if !ok {
		return
	}
	err := lastWins(m, d.modelNow(r.Context(), m.Scope.Owner(), m.Key), func(m modelapp.ModelView) error {
		_, err := d.catalog.UnbindUpstream(r.Context(), m.Scope, m.ID, m.Version, b.Ref())
		return err
	})
	if err != nil {
		d.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unlinked resolves `.../bindings/?override_api_id=x`, the channel's
// unlinked id x; ok is false once the old 404 or a 500 is written.
func (d *deps) unlinked(w http.ResponseWriter, r *http.Request) (modelapp.ChannelView, domain.UnlinkedBinding, bool) {
	owner, ok := d.owner(w, r)
	if !ok {
		return modelapp.ChannelView{}, domain.UnlinkedBinding{}, false
	}
	c, ok := d.channel(w, r, owner, r.PathValue("providerId"))
	if !ok {
		return c, domain.UnlinkedBinding{}, false
	}
	up := r.URL.Query().Get("override_api_id")
	if i := slices.IndexFunc(c.Unlinked, func(u domain.UnlinkedBinding) bool { return u.Upstream == up }); up != "" && i >= 0 {
		return c, c.Unlinked[i], true
	}
	fail(w, http.StatusNotFound, "binding not found")
	return c, domain.UnlinkedBinding{}, false
}

func (d *deps) updateUnlinked(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SupportedFormats []string `json:"supported_formats"`
	}
	if !decode(w, r, &body) {
		return
	}
	c, u, ok := d.unlinked(w, r)
	if !ok {
		return
	}
	if body.SupportedFormats != nil {
		set, err := domain.NewFormatSet(newFormats(body.SupportedFormats))
		if err == nil {
			err = lastWins(c, d.channelNow(r.Context(), c.Scope.Owner(), c.Key), func(c modelapp.ChannelView) error {
				_, err := d.channels.SetUnlinkedFormats(r.Context(), c.Scope, c.ID, c.Version, u.Upstream, set)
				return err
			})
		}
		switch {
		case isInvalidBindingFormats(err):
			invalidFormats(w)
			return
		case errors.Is(err, domain.ErrBindingNotFound), errors.Is(err, modelapp.ErrNotFound):
			fail(w, http.StatusNotFound, "binding not found")
			return
		case err != nil:
			d.internal(w, r, err)
			return
		}
		u.Formats = set
	}
	kit.JSON(w, http.StatusOK, unlinkedOut(u))
}

func (d *deps) deleteUnlinked(w http.ResponseWriter, r *http.Request) {
	c, u, ok := d.unlinked(w, r)
	if !ok {
		return
	}
	err := lastWins(c, d.channelNow(r.Context(), c.Scope.Owner(), c.Key), func(c modelapp.ChannelView) error {
		_, err := d.channels.RemoveUnlinked(r.Context(), c.Scope, c.ID, c.Version, u.Upstream)
		return err
	})
	if err != nil {
		d.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
