// Package machines is the old frontend's device routes over machine's use
// cases: GET /v1/machines lists the caller's paired computers, GET
// /v1/machines/install says where the client is downloaded, GET
// /v1/machines/pair/{code} and /v1/machines/pair?token= preview a pending
// pairing, POST /v1/machines/pair/confirm approves it, PATCH and DELETE
// /v1/machines/{id} rename and revoke. Bodies, codes and messages are old
// internal/machine/handler.go's.
package machines

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	machineapp "github.com/mochyai/mochy/internal/machine/app"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	machinehttp "github.com/mochyai/mochy/internal/machine/httpapi"
	"github.com/mochyai/mochy/internal/machine/proto"
)

type deps struct {
	svc      *machineapp.Service
	download string
	hostOnly bool
	log      *slog.Logger
}

// Register mounts the routes on mux over s; without user machines it
// mounts none, and the paths are the fallback 404 as on an old server with
// machines off. A server that is its own only machine serves the lists
// alone: there is nothing to pair, rename or revoke.
func Register(mux *http.ServeMux, s kit.Services) {
	if s.Machines.Service == nil {
		return
	}
	d := &deps{svc: s.Machines.Service, download: s.Machines.DownloadURL, hostOnly: s.Machines.HostOnly, log: s.Log()}
	mux.HandleFunc("GET /v1/machines", d.list)
	if d.hostOnly {
		return
	}
	mux.HandleFunc("GET /v1/machines/install", d.install)
	mux.HandleFunc("POST /v1/machines/pair/confirm", d.confirm)
	mux.HandleFunc("GET /v1/machines/pair", d.preview)
	mux.HandleFunc("GET /v1/machines/pair/{code}", d.preview)
	mux.HandleFunc("PATCH /v1/machines/{id}", d.rename)
	mux.HandleFunc("DELETE /v1/machines/{id}", d.revoke)
}

// view is the old machineView.
type view struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Hostname      string `json:"hostname"`
	Fingerprint   string `json:"fingerprint"`
	ClientVersion string `json:"client_version"`
	Online        bool   `json:"online"`
	// SupportsModelRequests: the connected daemon can send a channel's
	// model requests; known only while online.
	SupportsModelRequests bool       `json:"supports_model_requests"`
	CreatedAt             time.Time  `json:"created_at"`
	LastSeenAt            *time.Time `json:"last_seen_at"`
}

func viewOf(m machinedomain.StatusView) view {
	online := m.Presence == machinedomain.PresenceOnline
	v := view{ID: string(m.ID), Name: m.Name, OS: m.Meta.OS, Arch: m.Meta.Arch, Hostname: m.Meta.Hostname,
		Fingerprint: string(m.Fingerprint), ClientVersion: m.Meta.DaemonVersion, Online: online,
		SupportsModelRequests: online && m.Capabilities.HTTPRelay, CreatedAt: m.CreatedAt}
	if v.Name == "" {
		v.Name = v.Hostname
	}
	if !m.LastSeen.IsZero() {
		seen := m.LastSeen
		v.LastSeenAt = &seen
	}
	return v
}

// list is the caller's paired machines that are not revoked, oldest first.
// The desktop's own host is no device to pair, rename or revoke.
func (d *deps) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	ms, err := d.svc.ListMachines(r.Context(), p)
	if err != nil {
		d.fail(w, err, "list machines failed")
		return
	}
	out := make([]view, 0, len(ms))
	for _, m := range ms {
		if m.Origin == machinedomain.OriginPaired && m.Presence != machinedomain.PresenceRevoked {
			out = append(out, viewOf(m))
		}
	}
	slices.SortStableFunc(out, func(a, b view) int { return a.CreatedAt.Compare(b.CreatedAt) })
	kit.JSON(w, http.StatusOK, map[string]any{"machines": out})
}

func (d *deps) install(w http.ResponseWriter, r *http.Request) {
	if _, ok := principal(w, r); !ok {
		return
	}
	kit.JSON(w, http.StatusOK, map[string]string{"download_url": d.download})
}

// preview is the old PairPreview.
type preview struct {
	Code          string    `json:"code"`
	Hostname      string    `json:"hostname"`
	OS            string    `json:"os"`
	Arch          string    `json:"arch"`
	Fingerprint   string    `json:"fingerprint"`
	ClientVersion string    `json:"client_version"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// preview answers /pair/{code} for a typed code and /pair?token= for the
// link the daemon opened.
func (d *deps) preview(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	ref := machineapp.PairRef{Code: r.PathValue("code"), Token: r.URL.Query().Get("token")}
	pv, err := d.svc.PreviewPairing(r.Context(), p, ref)
	if err != nil {
		d.pairFail(w, err)
		return
	}
	kit.JSON(w, http.StatusOK, preview{Code: pv.Code.Display(), Hostname: pv.Meta.Hostname, OS: pv.Meta.OS,
		Arch: pv.Meta.Arch, Fingerprint: string(pv.Fingerprint), ClientVersion: pv.Meta.DaemonVersion, ExpiresAt: pv.ExpiresAt})
}

func (d *deps) confirm(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req struct {
		Code  string `json:"code"`
		Token string `json:"token"`
		Name  string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	ref := machineapp.PairRef{Code: req.Code, Token: req.Token}
	if err := d.svc.ApprovePairing(r.Context(), p, accountLabel(r.Context(), p), ref, req.Name); err != nil {
		d.pairFail(w, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]string{"status": "confirmed"})
}

func (d *deps) rename(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	name := machinedomain.CleanLabel(req.Name, machinedomain.MaxNameLen)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	id, ok := d.paired(w, r, p)
	if !ok {
		return
	}
	if err := d.svc.RenameMachine(r.Context(), p, id, name); err != nil {
		d.fail(w, err, "machine operation failed")
		return
	}
	m, err := d.svc.GetStatus(r.Context(), p.Owner, id)
	if err != nil {
		d.fail(w, err, "machine operation failed")
		return
	}
	kit.JSON(w, http.StatusOK, viewOf(m))
}

func (d *deps) revoke(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := d.paired(w, r, p)
	if !ok {
		return
	}
	if err := d.svc.RevokeMachine(r.Context(), p, id); err != nil {
		d.fail(w, err, "machine operation failed")
		return
	}
	d.log.InfoContext(r.Context(), "machine: revoked", "machine_id", id)
	w.WriteHeader(http.StatusNoContent)
}

// paired is the path's machine when p owns it, paired and not revoked; any
// other is the old 404, so ids are not probed.
func (d *deps) paired(w http.ResponseWriter, r *http.Request, p kernel.Principal) (kernel.MachineID, bool) {
	id, err := kernel.ParseID[kernel.MachineID](r.PathValue("id"))
	if err == nil {
		var m machinedomain.StatusView
		if m, err = d.svc.GetStatus(r.Context(), p.Owner, id); err == nil &&
			(m.Origin != machinedomain.OriginPaired || m.Presence == machinedomain.PresenceRevoked) {
			err = machinedomain.ErrNotOwner
		}
	}
	if err != nil {
		d.fail(w, err, "machine operation failed")
		return "", false
	}
	return id, true
}

// fail answers a management error: an unknown, revoked or foreign machine
// is the old 404 "machine not found", anything else a 500 with msg.
func (d *deps) fail(w http.ResponseWriter, err error, msg string) {
	if errors.Is(err, machinedomain.ErrNotOwner) || errors.Is(err, machinedomain.ErrMachineRevoked) ||
		errors.Is(err, machineapp.ErrNotFound) || errors.Is(err, kernel.ErrInvalidID) {
		writeError(w, http.StatusNotFound, "machine not found")
		return
	}
	d.log.Error("compat: machines", "err", err)
	writeError(w, http.StatusInternalServerError, msg)
}

func (d *deps) pairFail(w http.ResponseWriter, err error) {
	status, msg := machinehttp.Status(err)
	if status == http.StatusBadRequest && errors.Is(err, machinedomain.ErrInvalid) {
		msg = "invalid pairing request: give either a code or a token"
	}
	if status == http.StatusInternalServerError {
		d.log.Error("compat: pairing", "err", err)
	}
	writeError(w, status, msg)
}

// accountLabel is what the daemon shows its user before it confirms, so
// they can tell which account the machine is about to be bound to: the
// login's email, else its name, else its subject.
func accountLabel(ctx context.Context, p kernel.Principal) string {
	ext, _ := identity.ExternalFrom(ctx)
	return cmp.Or(ext.Profile.Email, p.DisplayName, p.Subject)
}

func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok || p.Owner == "" {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return kernel.Principal{}, false
	}
	return p, true
}

// maxBody is the old handler's request bound.
const maxBody = 16 << 10

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err == nil {
		err = proto.DecodeStrict(data, v)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, status int, msg string) {
	kit.JSON(w, status, map[string]string{"error": msg})
}
