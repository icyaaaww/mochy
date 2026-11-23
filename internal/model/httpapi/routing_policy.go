package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type routingPolicyJSON struct {
	StickyTTLSec         int  `json:"sticky_ttl_sec"`
	SlowTTFTSec          int  `json:"slow_ttft_sec"`
	SlowTTFTAuto         bool `json:"slow_ttft_auto"`
	FirstFrameTimeoutSec int  `json:"first_frame_timeout_sec"`
}

func routingPolicyOf(p domain.RoutingPolicy) routingPolicyJSON {
	return routingPolicyJSON{
		StickyTTLSec:         int(p.StickyTTL / time.Second),
		SlowTTFTSec:          int(p.SlowTTFT / time.Second),
		SlowTTFTAuto:         p.SlowTTFTAuto,
		FirstFrameTimeoutSec: int(p.FirstFrameTimeout / time.Second),
	}
}

type routingPolicyRoutes struct {
	svc *app.Settings
	log *slog.Logger
}

func (h routingPolicyRoutes) register(mux *http.ServeMux) {
	mux.Handle("GET /routing-policy", handle(userScope, h.log, h.get))
	mux.Handle("PUT /routing-policy", handle(userScope, h.log, h.update))
}

func (h routingPolicyRoutes) get(r *http.Request, c caller) (int, any, error) {
	p, err := h.svc.RoutingPolicy(r.Context(), c.owner)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, routingPolicyOf(p), nil
}

func (h routingPolicyRoutes) update(r *http.Request, c caller) (int, any, error) {
	var patch domain.RoutingOverrides
	if err := decode(r, &patch); err != nil {
		return 0, nil, err
	}
	p, err := h.svc.UpdateRoutingPolicy(r.Context(), c.owner, patch)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, routingPolicyOf(p), nil
}
