package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/app"
	"github.com/mochyai/mochy/internal/identity/domain"
)

// TimeZonePath is where host mounts TimeZone, under /api/, in every form:
// local identity has no account routes, yet its user has a time zone.
const TimeZonePath = "/user/time-zone"

// timeZoneBody is the user's time zone, an IANA name, "" when unset.
type timeZoneBody struct {
	TimeZone string `json:"time_zone"`
}

// TimeZone serves GET and PUT of the caller's time zone at TimeZonePath.
func TimeZone(p *app.Profiles) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /user/time-zone", func(w http.ResponseWriter, r *http.Request) {
		pr, ok := identity.PrincipalFrom(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
			return
		}
		zone, err := p.TimeZone(r.Context(), pr.Owner)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read the time zone"})
			return
		}
		writeJSON(w, http.StatusOK, timeZoneBody{TimeZone: zone})
	})
	mux.HandleFunc("PUT /user/time-zone", func(w http.ResponseWriter, r *http.Request) {
		pr, ok := identity.PrincipalFrom(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
			return
		}
		var body timeZoneBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be {\"time_zone\": \"<IANA name>\"}"})
			return
		}
		switch err := p.SetTimeZone(r.Context(), pr, body.TimeZone); {
		case errors.Is(err, domain.ErrInvalidTimeZone):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "time_zone must be an IANA time zone name, such as Asia/Shanghai"})
		case errors.Is(err, app.ErrVersionConflict):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "the profile changed meanwhile; try again"})
		case err != nil:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to store the time zone"})
		default:
			writeJSON(w, http.StatusOK, body)
		}
	})
	return mux
}
