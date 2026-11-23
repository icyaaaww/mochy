package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/mochyai/mochy/internal/model/app"
)

type settingsRoutes struct {
	settings *app.Settings
	log      *slog.Logger
}

func (h settingsRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /model/settings", handle(userScope, h.log, h.get))
	mux.Handle("PUT /model/settings", handle(userScope, h.log, h.put))
}

type modelSettingsJSON struct {
	ManualChannelSwitch bool `json:"manual_channel_switch"`
}

type modelSettingsPatchJSON struct {
	ManualChannelSwitch *bool `json:"manual_channel_switch"`
}

func (h settingsRoutes) get(r *http.Request, c caller) (int, any, error) {
	on, err := h.settings.ManualSwitch(r.Context(), c.owner)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, modelSettingsJSON{ManualChannelSwitch: on}, nil
}

func (h settingsRoutes) put(r *http.Request, c caller) (int, any, error) {
	var in modelSettingsPatchJSON
	if err := decodeLimit(r, &in, maxSettingsBody); err != nil {
		return 0, nil, err
	}
	if in.ManualChannelSwitch == nil {
		return 0, nil, fmt.Errorf("%w: manual_channel_switch is required", errBadRequest)
	}
	if err := h.settings.SetManualSwitch(r.Context(), c.owner, *in.ManualChannelSwitch); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, modelSettingsJSON{ManualChannelSwitch: *in.ManualChannelSwitch}, nil
}
