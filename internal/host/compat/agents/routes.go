package agents

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

var errForbidden = errors.New("forbidden")

func (d *deps) principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.Error(w, d.log, kit.CodeForbidden, errForbidden)
	}
	return p, ok
}

// fail writes the old handlers' body {error}.
func fail(w http.ResponseWriter, status int, msg string) {
	kit.JSON(w, status, map[string]string{"error": msg})
}

// internal logs err and writes a 500 without its text.
func (d *deps) internal(w http.ResponseWriter, r *http.Request, err error) {
	d.log.ErrorContext(r.Context(), "compat/agents: request failed", "path", r.URL.Path, "err", err)
	fail(w, http.StatusInternalServerError, "internal error")
}

// newID is the old server-generated agent id.
func newID() domain.PresetID {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return domain.PresetID("agent_" + hex.EncodeToString(b[:]))
}

// readAgent decodes and checks an old agent body; ok is false once the
// old 400 is written.
func (d *deps) readAgent(w http.ResponseWriter, r *http.Request, p kernel.Principal) (domain.Spec, []modelapp.ModelEntry, bool) {
	var in agentIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, kit.MaxWriteBody)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return domain.Spec{}, nil, false
	}
	if in.Name == "" {
		fail(w, http.StatusBadRequest, "name is required")
		return domain.Spec{}, nil, false
	}
	for _, t := range in.Tools {
		if !d.groups.known(t) {
			fail(w, http.StatusBadRequest, fmt.Sprintf("unknown tool: %s", t))
			return domain.Spec{}, nil, false
		}
	}
	if len(in.Skills) > 0 {
		skills, problems, err := d.skills.Do(r.Context(), p)
		if err != nil {
			d.internal(w, r, err)
			return domain.Spec{}, nil, false
		}
		for _, s := range in.Skills {
			if !slices.ContainsFunc(skills, func(k domain.Skill) bool { return string(k.Name) == s }) {
				for _, pr := range problems {
					if pr.Source == domain.SourceUser && pr.Name == "" {
						d.internal(w, r, pr.Err)
						return domain.Spec{}, nil, false
					}
				}
				fail(w, http.StatusBadRequest, fmt.Sprintf("unknown skill: %s", s))
				return domain.Spec{}, nil, false
			}
		}
	}
	entries, err := d.models.List(r.Context(), p.Owner)
	if err != nil {
		d.internal(w, r, err)
		return domain.Spec{}, nil, false
	}
	s, err := spec(in, entries)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return domain.Spec{}, nil, false
	}
	return s, entries, true
}

// writeFailed maps a failed preset write to the old status and text.
func (d *deps) writeFailed(w http.ResponseWriter, r *http.Request, id domain.PresetID, name string, err error) {
	switch {
	case errors.Is(err, domain.ErrNameTaken):
		fail(w, http.StatusConflict, fmt.Sprintf("agent name %q already exists", name))
	case errors.Is(err, domain.ErrPresetNotFound), errors.Is(err, domain.ErrBuiltinReadOnly):
		fail(w, http.StatusNotFound, fmt.Sprintf("agent not found: %s", id))
	case errors.Is(err, domain.ErrInvalidSpec), errors.Is(err, domain.ErrUnknownSkill):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		d.internal(w, r, err)
	}
}

// current reads a user agent; ok is false once the old 404 is written.
func (d *deps) current(w http.ResponseWriter, r *http.Request, p kernel.Principal, id domain.PresetID) (domain.PresetView, bool) {
	if domain.IsBuiltinID(id) {
		fail(w, http.StatusNotFound, fmt.Sprintf("agent not found: %s", id))
		return domain.PresetView{}, false
	}
	v, err := d.get.Do(r.Context(), p, id)
	if errors.Is(err, domain.ErrPresetNotFound) {
		fail(w, http.StatusNotFound, fmt.Sprintf("agent not found: %s", id))
		return domain.PresetView{}, false
	}
	if err != nil {
		d.internal(w, r, err)
		return domain.PresetView{}, false
	}
	return v, true
}
