// Package prefs is the old account preferences contract: GET and PUT
// /v1/preferences and its stream /v1/preferences/events. Each switch stays
// with its owner (memory, capture's consent, model's manual channel
// switch); the routes only read them together and write the ones a body
// names.
package prefs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	captureapp "github.com/mochyai/mochy/internal/capture/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// maxBody is the old PUT cap.
const maxBody = 4096

// Preferences is the old UserPreferences body, fields in the old order.
type Preferences struct {
	ExperienceImprovementEnabled bool `json:"experience_improvement_enabled"`
	MemoryEnabled                bool `json:"memory_enabled"`
	ManualChannelSwitch          bool `json:"manual_channel_switch"`
}

// PreferencesPatch is a PUT body: a nil switch is left as it is.
type PreferencesPatch struct {
	MemoryEnabled                *bool `json:"memory_enabled,omitempty"`
	ExperienceImprovementEnabled *bool `json:"experience_improvement_enabled,omitempty"`
	ManualChannelSwitch          *bool `json:"manual_channel_switch,omitempty"`
}

var errEmptyPatch = errors.New("no preference field set")

// The owners' use cases, declared here with only the methods used. A
// write runs inside the PUT's one tx.
type (
	memorySwitch interface {
		Get(ctx context.Context, p kernel.Principal) (memorydomain.MemorySettings, error)
		SetEnabledIn(ctx context.Context, tx store.Tx, p kernel.Principal, on bool) (memorydomain.MemorySettings, error)
	}
	consent interface {
		Get(ctx context.Context, p kernel.Principal) (captureapp.ConsentView, error)
		SetIn(tx store.Tx, p kernel.Principal, on bool) (captureapp.ConsentView, error)
	}
	manualSwitch interface {
		ManualSwitch(ctx context.Context, owner kernel.OwnerID) (bool, error)
		SetManualSwitchIn(tx store.Tx, owner kernel.OwnerID, on bool) error
	}
	transactor interface {
		InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error
	}
)

type deps struct {
	memory  memorySwitch
	consent consent
	manual  manualSwitch
	tx      transactor
	watch   func(ctx context.Context, owner kernel.OwnerID) <-chan struct{}
	clk     kernel.Clock
	log     *slog.Logger
}

// Register mounts the old preference routes on mux over s. Any other
// method on their paths is the old router's plain-text 404, not the compat
// JSON fallback (difftest s14 "post").
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{memory: s.Prefs.Memory, consent: s.Prefs.Consent, manual: s.ModelSettings, tx: s.Prefs.Tx,
		watch: s.Prefs.Watch, clk: s.Clock, log: s.Log()}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/preferences", d.get)
	mux.HandleFunc("PUT /v1/preferences", d.put)
	mux.HandleFunc("GET /v1/preferences/events", d.stream)
	mux.HandleFunc("/v1/preferences", http.NotFound)
	mux.HandleFunc("/v1/preferences/events", http.NotFound)
}

func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
	}
	return p, ok
}

func (d *deps) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	prefs, err := d.read(r.Context(), p)
	if err != nil {
		kit.Error(w, d.log, kit.CodeInternal, err)
		return
	}
	kit.JSON(w, http.StatusOK, prefs)
}

// put writes each switch the body names to its owner, all in one Tx,
// then answers the whole value. A body that does not decode calls nothing.
func (d *deps) put(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	patch, err := decodePatch(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		kit.JSON(w, http.StatusBadRequest, map[string]string{"error": "invalid preferences: " + err.Error()})
		return
	}
	if err := d.apply(r.Context(), p, patch); err != nil {
		kit.Error(w, d.log, kit.CodeInternal, err)
		return
	}
	d.get(w, r)
}

func decodePatch(body io.Reader) (PreferencesPatch, error) {
	var patch PreferencesPatch
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&patch); err != nil {
		return patch, err
	}
	if patch.MemoryEnabled == nil && patch.ExperienceImprovementEnabled == nil && patch.ManualChannelSwitch == nil {
		return patch, errEmptyPatch
	}
	return patch, nil
}

// casRetries redoes the Tx after a lost owner CAS: a concurrent PUT of
// the same switch moved its row.
const casRetries = 3

// apply writes every switch patch names in one Tx: all of them or none.
func (d *deps) apply(ctx context.Context, p kernel.Principal, patch PreferencesPatch) error {
	var err error
	for range casRetries {
		err = d.tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return d.write(ctx, tx, p, patch) })
		if !errors.Is(err, memoryapp.ErrVersionConflict) && !errors.Is(err, captureapp.ErrVersionConflict) {
			return err
		}
	}
	return err
}

func (d *deps) write(ctx context.Context, tx store.Tx, p kernel.Principal, patch PreferencesPatch) error {
	if v := patch.MemoryEnabled; v != nil {
		if _, err := d.memory.SetEnabledIn(ctx, tx, p, *v); err != nil {
			return err
		}
	}
	if v := patch.ExperienceImprovementEnabled; v != nil {
		if _, err := d.consent.SetIn(tx, p, *v); err != nil {
			return err
		}
	}
	if v := patch.ManualChannelSwitch; v != nil {
		return d.manual.SetManualSwitchIn(tx, p.Owner, *v)
	}
	return nil
}

// read is the whole value, each switch from its owner.
func (d *deps) read(ctx context.Context, p kernel.Principal) (Preferences, error) {
	mem, err := d.memory.Get(ctx, p)
	if err != nil {
		return Preferences{}, err
	}
	c, err := d.consent.Get(ctx, p)
	if err != nil {
		return Preferences{}, err
	}
	manual, err := d.manual.ManualSwitch(ctx, p.Owner)
	if err != nil {
		return Preferences{}, err
	}
	return Preferences{ExperienceImprovementEnabled: c.On, MemoryEnabled: mem.Enabled(), ManualChannelSwitch: manual}, nil
}
