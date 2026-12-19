package httpapi

import (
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
	ManualChannelSwitch bool   `json:"manual_channel_switch"`
	DefaultImageModel   string `json:"default_image_model"`
	TitleSummaryEnabled bool   `json:"title_summary_enabled"`
	TitleSummaryModel   string `json:"title_summary_model"`
}

type modelSettingsPatchJSON struct {
	ManualChannelSwitch *bool   `json:"manual_channel_switch"`
	DefaultImageModel   *string `json:"default_image_model"`
	TitleSummaryEnabled *bool   `json:"title_summary_enabled"`
	TitleSummaryModel   *string `json:"title_summary_model"`
}

func (h settingsRoutes) get(r *http.Request, c caller) (int, any, error) {
	st, err := h.settings.OwnerSettings(r.Context(), c.owner)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, modelSettingsJSON{
		ManualChannelSwitch: st.ManualChannelSwitch,
		DefaultImageModel:   st.DefaultImageModel,
		TitleSummaryEnabled: st.TitleSummaryEnabled,
		TitleSummaryModel:   st.TitleSummaryModel,
	}, nil
}

func (h settingsRoutes) put(r *http.Request, c caller) (int, any, error) {
	var in modelSettingsPatchJSON
	if err := decodeLimit(r, &in, maxSettingsBody); err != nil {
		return 0, nil, err
	}
	st, err := h.settings.UpdateOwnerSettings(r.Context(), c.owner, app.OwnerSettingsPatch{
		ManualChannelSwitch: in.ManualChannelSwitch,
		DefaultImageModel:   in.DefaultImageModel,
		TitleSummaryEnabled: in.TitleSummaryEnabled,
		TitleSummaryModel:   in.TitleSummaryModel,
	})
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, modelSettingsJSON{
		ManualChannelSwitch: st.ManualChannelSwitch,
		DefaultImageModel:   st.DefaultImageModel,
		TitleSummaryEnabled: st.TitleSummaryEnabled,
		TitleSummaryModel:   st.TitleSummaryModel,
	}, nil
}
