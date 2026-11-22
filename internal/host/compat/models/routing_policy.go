package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/model/domain"
)

type routingPolicyOut struct {
	StickyTTLSec         int  `json:"sticky_ttl_sec"`
	SlowTTFTSec          int  `json:"slow_ttft_sec"`
	SlowTTFTAuto         bool `json:"slow_ttft_auto"`
	FirstFrameTimeoutSec int  `json:"first_frame_timeout_sec"`
}

func routingPolicyOutOf(p domain.RoutingPolicy) routingPolicyOut {
	return routingPolicyOut{
		StickyTTLSec:         int(p.StickyTTL / time.Second),
		SlowTTFTSec:          int(p.SlowTTFT / time.Second),
		SlowTTFTAuto:         p.SlowTTFTAuto,
		FirstFrameTimeoutSec: int(p.FirstFrameTimeout / time.Second),
	}
}

func (d *deps) getRoutingPolicy(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	p, err := d.settings.RoutingPolicy(r.Context(), owner)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, routingPolicyOutOf(p))
}

func (d *deps) updateRoutingPolicy(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	var patch domain.RoutingOverrides
	if !decodeStrict(w, r, &patch) {
		return
	}
	p, err := d.settings.UpdateRoutingPolicy(r.Context(), owner, patch)
	switch {
	case errors.Is(err, domain.ErrInvalidRoutingPolicy):
		fail(w, http.StatusBadRequest, err.Error())
	case err != nil:
		d.internal(w, r, err)
	default:
		kit.JSON(w, http.StatusOK, routingPolicyOutOf(p))
	}
}

// decodeStrict reads a JSON object into v while rejecting unknown fields and
// trailing tokens.
func decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, kit.MaxWriteBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

// routingPolicyField reads a channel's routing_policy: absent or null keeps
// existing overrides (nil), {} clears them, and an object replaces them.
func routingPolicyField(w http.ResponseWriter, raw json.RawMessage) (*domain.RoutingOverrides, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, true
	}
	var ov domain.RoutingOverrides
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ov); err != nil {
		fail(w, http.StatusBadRequest, "invalid request body")
		return nil, false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "invalid request body")
		return nil, false
	}
	return &ov, true
}
