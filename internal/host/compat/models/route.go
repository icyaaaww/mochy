package models

import (
	"context"
	"errors"
	"net/http"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type hopOut struct {
	ProviderID        string `json:"provider_id"`
	ProviderName      string `json:"provider_name"`
	ExecutionMode     string `json:"execution_mode"`
	Available         bool   `json:"available"`
	Reason            string `json:"reason,omitempty"`
	Sticky            bool   `json:"sticky,omitempty"`
	StickyExpiresInMs int64  `json:"sticky_expires_in_ms,omitempty"`
}

// modeOf is the old execution_mode of a location.
func modeOf(k egressdomain.Location) string {
	if k == egressdomain.LocationBrowser {
		return modeClient
	}
	return string(k)
}

// shown reports whether the old preview listed a hop: it listed the usable
// channels and those skipped only because their executor is away; a
// disabled, keyless or unservable channel was never a candidate.
func shown(h modelapp.PreviewHop) bool {
	return h.Available || h.Reason == domain.SkipMachineUnavailable || h.Reason == domain.SkipClientUnavailable
}

// route is GET /v1/models/{id}/route: the channels the next request would
// try, in order; {hops: []} (never null) reads as the default channel. The
// executor ids are accepted and unused until the browser executor (MP-45)
// lets a tab's executor be judged.
func (d *deps) route(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	hops := []hopOut{}
	v, err := d.settings.ModelByKey(r.Context(), owner, r.PathValue("id"))
	if errors.Is(err, modelapp.ErrNotFound) {
		kit.JSON(w, http.StatusOK, map[string][]hopOut{"hops": hops})
		return
	}
	if err != nil {
		d.internal(w, r, err)
		return
	}
	var branch kernel.BranchID
	if sid := r.URL.Query().Get("session_id"); sid != "" {
		if b, parseErr := kit.Session(sid); parseErr == nil {
			branch = b
		}
	}
	p, err := d.router.Preview(r.Context(), owner, v.ID, branch, "")
	if err != nil && !errors.Is(err, domain.ErrNoCandidate) {
		d.internal(w, r, err)
		return
	}
	for _, h := range p.Hops {
		if shown(h) {
			hops = append(hops, hopOut{ProviderID: h.Key, ProviderName: h.Name, ExecutionMode: modeOf(h.Location.Kind),
				Available: h.Available, Reason: string(h.Reason), Sticky: h.Sticky, StickyExpiresInMs: h.StickyExpiresInMs})
		}
	}
	kit.JSON(w, http.StatusOK, map[string][]hopOut{"hops": hops})
}

// thinking is GET /v1/models/{id}/thinking (old route_preview.go
// ThinkingLevels): the levels the next request can choose from, least
// first; {levels: []}, never null.
func (d *deps) thinking(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	levels := []kernel.ThinkingLevel{}
	key := r.PathValue("id")
	v, err := d.settings.ModelByKey(r.Context(), owner, key)
	switch {
	case errors.Is(err, modelapp.ErrNotFound) || (err == nil && d.officialModel[key]):
	case err != nil:
		d.internal(w, r, err)
		return
	default:
		next, err := d.nextLadder(r.Context(), owner, v)
		if err != nil {
			d.internal(w, r, err)
			return
		}
		levels = append(levels, next...)
	}
	kit.JSON(w, http.StatusOK, map[string][]kernel.ThinkingLevel{"levels": levels})
}

// nextLadder is v's ladder as the catalog gives it (laddersOut): the
// user's when set, else the family's on the first candidate's protocol,
// none while no channel would serve v. A model that does not output text
// has neither, whatever family its key reads as.
func (d *deps) nextLadder(ctx context.Context, owner kernel.OwnerID, v modelapp.ModelView) ([]kernel.ThinkingLevel, error) {
	user, official := laddersOut(v.Key, v.ReferenceModel, domain.EffectiveCapabilities(v.Key, v.Caps))
	if user != nil || official == nil {
		return user, nil
	}
	p, err := d.router.Preview(ctx, owner, v.ID, "", "")
	if err != nil && !errors.Is(err, domain.ErrNoCandidate) {
		return nil, err
	}
	if len(p.Candidates) == 0 {
		return nil, nil
	}
	family, _ := domain.FamilyFor(v.Key, v.ReferenceModel)
	return family.Levels(p.Candidates[0].Format), nil
}
