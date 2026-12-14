package agents

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// listAgents is the owner's own agents in list order, as the old list had
// no built-ins, with the deployment's defaults.
func (d *deps) listAgents(w http.ResponseWriter, r *http.Request) {
	p, ok := d.principal(w, r)
	if !ok {
		return
	}
	views, err := d.list.Do(r.Context(), p)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	entries, err := d.models.List(r.Context(), p.Owner)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	agents := []agentOut{}
	for _, v := range views {
		if !v.ReadOnly {
			agents = append(agents, d.out(v, entries))
		}
	}
	kit.JSON(w, http.StatusOK, map[string]any{"agents": agents, "default_model": d.model,
		"runtime_config_supported": true, "default_config": d.defaultConfig(entries)})
}

// defaultConfig is the deployment's agent defaults in the old shape.
func (d *deps) defaultConfig(entries []modelapp.ModelEntry) configOut {
	s := d.defaults.Do()
	c := configOut{Model: d.model, Thinking: thinkingOut(s.Thinking), SystemPrompt: s.Instructions,
		Tools: d.groups.names(s.ToolGroups), Skills: []string{}}
	if c.Tools == nil {
		c.Tools = []string{}
	}
	if s.Model != "" {
		if e, ok := modelByKey(entries, string(s.Model)); ok {
			c.Model = e.Key
		}
	}
	if s.ImageModel != "" {
		c.ImageModel = string(s.ImageModel)
		if e, ok := modelByKey(entries, string(s.ImageModel)); ok {
			c.ImageModel = e.Key
		}
	}
	for _, k := range s.Skills {
		c.Skills = append(c.Skills, string(k))
	}
	return c
}

func (d *deps) createAgent(w http.ResponseWriter, r *http.Request) {
	p, ok := d.principal(w, r)
	if !ok {
		return
	}
	s, entries, ok := d.readAgent(w, r, p)
	if !ok {
		return
	}
	id := domain.NewPresetID()
	v, err := d.create.Do(r.Context(), p, id, s)
	if err != nil {
		d.writeFailed(w, r, id, s.Name, err)
		return
	}
	kit.JSON(w, http.StatusCreated, d.out(v, entries))
}

func (d *deps) getAgent(w http.ResponseWriter, r *http.Request) {
	p, ok := d.principal(w, r)
	if !ok {
		return
	}
	v, ok := d.current(w, r, p, domain.PresetID(r.PathValue("id")))
	if !ok {
		return
	}
	entries, err := d.models.List(r.Context(), p.Owner)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, d.out(v, entries))
}

// latest runs write at the agent's current version, re-reading it while a
// concurrent writer wins the CAS: the old frontend sends no version and the
// old store had none, so the later write stays (old internal/data). Each
// lost CAS means another write landed, so the loop ends. ok is false once a
// response is written.
func (d *deps) latest(w http.ResponseWriter, r *http.Request, p kernel.Principal, id domain.PresetID, write func(version int64) error) (bool, error) {
	for {
		cur, ok := d.current(w, r, p, id)
		if !ok {
			return false, nil
		}
		if err := write(cur.Ref.Version); !errors.Is(err, domain.ErrConflict) {
			return true, err
		}
	}
}

// updateAgent replaces the agent whole and answers it as read back, with
// its new updated_at (old agent_handler update re-fetched it).
func (d *deps) updateAgent(w http.ResponseWriter, r *http.Request) {
	p, ok := d.principal(w, r)
	if !ok {
		return
	}
	id := domain.PresetID(r.PathValue("id"))
	s, entries, ok := d.readAgent(w, r, p)
	if !ok {
		return
	}
	ok, err := d.latest(w, r, p, id, func(version int64) error {
		_, err := d.update.Do(r.Context(), p, id, s, version)
		return err
	})
	switch {
	case !ok:
	case err != nil:
		d.writeFailed(w, r, id, s.Name, err)
	default:
		if v, ok := d.current(w, r, p, id); ok {
			kit.JSON(w, http.StatusOK, d.out(v, entries))
		}
	}
}

func (d *deps) deleteAgent(w http.ResponseWriter, r *http.Request) {
	p, ok := d.principal(w, r)
	if !ok {
		return
	}
	id := domain.PresetID(r.PathValue("id"))
	ok, err := d.latest(w, r, p, id, func(version int64) error {
		return d.del.Do(r.Context(), p, id, version)
	})
	switch {
	case !ok:
	case err != nil:
		d.writeFailed(w, r, id, "", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (d *deps) reorderAgents(w http.ResponseWriter, r *http.Request) {
	p, ok := d.principal(w, r)
	if !ok {
		return
	}
	var in struct {
		IDs []domain.PresetID `json:"ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, kit.MaxWriteBody)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(in.IDs) == 0 {
		fail(w, http.StatusBadRequest, "ids must not be empty")
		return
	}
	err := d.reorder.Do(r.Context(), p, in.IDs)
	switch {
	case errors.Is(err, domain.ErrInvalidOrder), errors.Is(err, domain.ErrInvalidSpec):
		fail(w, http.StatusBadRequest, "ids do not match existing agents")
	case err != nil:
		d.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
