package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// sessionMachine is environment's SessionMachine.
type sessionMachine interface {
	Get(ctx context.Context, p kernel.Principal, b kernel.BranchID) (kernel.MachineID, error)
	Set(ctx context.Context, p kernel.Principal, b kernel.BranchID, m kernel.MachineID) error
}

// codeInvalidBody is the old route's code of a bad PUT body.
const codeInvalidBody = "invalid_request_body"

func decodeMachineID(w http.ResponseWriter, r *http.Request) (kernel.MachineID, bool) {
	var body struct {
		MachineID *string `json:"machine_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.MachineID == nil {
		msg := "machine_id is required"
		if err != nil {
			msg = "invalid request body: " + err.Error()
		}
		kit.JSON(w, http.StatusBadRequest, map[string]string{"code": codeInvalidBody, "error": msg})
		return "", false
	}
	return kernel.MachineID(strings.TrimSpace(*body.MachineID)), true
}

// machine answers GET /v1/sessions/{id}/machine as the old route did:
// {"machine_id"} of the machine the branch mounts, "" for none (or one
// revoked since). Any branch the caller cannot reach, unknown or malformed
// ones included, is 403, so ids are not probed.
func (d *deps) machine(w http.ResponseWriter, r *http.Request) {
	p, b, ok := d.machineBranch(w, r)
	if !ok {
		return
	}
	m, err := d.mount.Get(r.Context(), p, b)
	if err != nil {
		d.failMachine(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]string{"machine_id": string(m)})
}

// setMachine answers PUT /v1/sessions/{id}/machine {"machine_id"} as the
// old route did: it mounts the machine, replacing the mounted one, or
// unmounts with "", and answers 200 {"machine_id"} of what is mounted now.
// It neither moves the focus nor tells the agent. A bad body is 400; a
// branch or machine the caller does not own is 403.
func (d *deps) setMachine(w http.ResponseWriter, r *http.Request) {
	m, ok := decodeMachineID(w, r)
	if !ok {
		return
	}
	p, b, ok := d.machineBranch(w, r)
	if !ok {
		return
	}
	if err := d.mount.Set(r.Context(), p, b, m); err != nil {
		d.failMachine(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]string{"machine_id": string(m)})
}

// machineBranch is the caller and the path's branch; ok is false once a
// reply is written. The old route folded not-found into forbidden.
func (d *deps) machineBranch(w http.ResponseWriter, r *http.Request) (kernel.Principal, kernel.BranchID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return p, "", false
	}
	b, err := kit.Session(r.PathValue("id"))
	if err != nil {
		d.fail(w, r, errForbidden)
		return p, "", false
	}
	owner, err := d.owners.BranchOwner(r.Context(), b)
	switch {
	case errors.Is(err, kit.ErrNoBranch), err == nil && owner != p.Owner:
		d.fail(w, r, errForbidden)
		return p, "", false
	case err != nil:
		d.fail(w, r, err)
		return p, "", false
	}
	if d.branches != nil {
		ok, err := d.branches.Exists(r.Context(), p.Owner, b)
		if err != nil {
			d.fail(w, r, err)
			return p, "", false
		}
		if !ok {
			d.fail(w, r, errForbidden)
			return p, "", false
		}
	}
	return p, b, true
}

func (d *deps) failMachine(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, envdomain.ErrForeignOwner) {
		err = errForbidden
	}
	d.fail(w, r, err)
}
