package chat

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// switchBodyLimit bounds the switch-channel body (old 4 KiB).
const switchBodyLimit = 4 << 10

// switchChannel makes the branch's run stop retrying its channel and
// switch now, wherever it runs (old internal/api/chat.go switchChannel).
// The optional body {"provider_id","from_provider_id"} names the provider
// to switch to ("": the next channel) and the one the user saw the run on:
// a run already off it drops the request. 200 {"status":"switching"},
// also when the request reaches no call, as the old one published it
// for whatever process held the run; 400 unknown_channel when the provider
// has no channel for the run's model; 404 when the branch has no run of
// the caller's.
func (d *deps) switchChannel(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body struct {
		ProviderID     string `json:"provider_id"`
		FromProviderID string `json:"from_provider_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, switchBodyLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		kit.JSON(w, http.StatusBadRequest, map[string]string{"code": kit.CodeInvalidBody, "error": "invalid request body: " + err.Error()})
		return
	}
	b, err := kit.Session(r.PathValue("id"))
	var run *rundomain.Record
	if err == nil {
		run, err = d.runOf(r.Context(), p, b)
	}
	var cfg agentdomain.RunConfig
	if err == nil {
		cfg, err = agentapp.DecodeRunConfig(run.Config.Body)
	}
	if err == nil {
		err = d.routes.SwitchNow(r.Context(), p.Owner, b, modeldomain.ModelID(cfg.Model),
			strings.TrimSpace(body.FromProviderID), strings.TrimSpace(body.ProviderID))
	}
	switch {
	case err == nil:
		kit.JSON(w, http.StatusOK, map[string]string{"status": "switching"})
	case errors.Is(err, modeldomain.ErrUnknownChannel):
		kit.JSON(w, http.StatusBadRequest, map[string]string{"code": "unknown_channel", "error": modeldomain.ErrUnknownChannel.Error()})
	case errors.Is(err, kernel.ErrInvalidID), errors.Is(err, errNoRun):
		errorBody(w, http.StatusNotFound, errNoRun.Error())
	default:
		kit.Error(w, d.log, kit.CodeInternal, err)
	}
}
