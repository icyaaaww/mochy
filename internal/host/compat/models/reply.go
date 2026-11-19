package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

var errForbidden = errors.New("forbidden")

// owner is the caller; ok is false once the 403 is written.
func (d *deps) owner(w http.ResponseWriter, r *http.Request) (kernel.OwnerID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.Error(w, d.log, kit.CodeForbidden, errForbidden)
		return "", false
	}
	return p.Owner, true
}

// decode reads the JSON body into v; ok is false once the old 400 is
// written.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, kit.MaxWriteBody)).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

// fail writes the old handlers' body {error}.
func fail(w http.ResponseWriter, status int, msg string) {
	kit.JSON(w, status, map[string]string{"error": msg})
}

// failCode writes the old typed body {code, error}.
func failCode(w http.ResponseWriter, status int, code, msg string) {
	kit.JSON(w, status, map[string]string{"code": code, "error": msg})
}

// internal logs err and writes a 500 without its text.
func (d *deps) internal(w http.ResponseWriter, r *http.Request, err error) {
	d.log.ErrorContext(r.Context(), "compat/models: request failed", "path", r.URL.Path, "err", err)
	fail(w, http.StatusInternalServerError, "internal error")
}

// The old frontend names openairesponses "openai-response"; every other
// format has the same name on both sides.
const oldOpenAIResponses = "openai-response"

func oldFormat(f domain.Format) string {
	if f == domain.FormatOpenAIResponses {
		return oldOpenAIResponses
	}
	return string(f)
}

func oldFormats(fs []domain.Format) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = oldFormat(f)
	}
	return out
}

func newFormats(ss []string) []domain.Format {
	if ss == nil {
		return nil
	}
	out := make([]domain.Format, len(ss))
	for i, s := range ss {
		if s == oldOpenAIResponses {
			s = string(domain.FormatOpenAIResponses)
		}
		out[i] = domain.Format(s)
	}
	return out
}

// providerFormats is a provider's supported_formats as a channel lists
// them: a name the server cannot store is openai, which old factoryOf sent it as,
// and a repeat is kept once. nil (absent) stays nil; an empty list is the
// default, openai alone, since a channel lists at least one.
func providerFormats(ss []string) []domain.Format {
	if ss == nil {
		return nil
	}
	out := []domain.Format{}
	for _, f := range newFormats(ss) {
		if _, err := domain.ParseStoredFormat(string(f)); err != nil {
			f = domain.FormatOpenAI
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		out = append(out, domain.FormatOpenAI)
	}
	return out
}

// formatsUpdate is the formats and endpoints an update writes: absent
// formats keep both as the body says; a list sets the formats, and an
// empty one also clears the endpoints, as the old handler pruned them all.
func formatsUpdate(ss []string, endpoints *domain.Endpoints) ([]domain.Format, *domain.Endpoints) {
	if ss != nil && len(ss) == 0 {
		return providerFormats(ss), &domain.Endpoints{}
	}
	return providerFormats(ss), endpoints
}

func (d *deps) listFormats(w http.ResponseWriter, _ *http.Request) {
	kit.JSON(w, http.StatusOK, map[string][]string{"formats": oldFormats(domain.SupportedFormats())})
}
