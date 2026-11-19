// Package inbox is the old session inbox contract over the native run and
// inbox use cases: POST /v1/sessions/{id}/inbox queues a user message (and
// wakes an idle branch), GET lists the queue, DELETE withdraws an item and
// PATCH changes when it is delivered. Items are addressed by their seq.
package inbox

import (
	"context"
	"log/slog"
	"net/http"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
)

// The use cases the routes call, declared here with only the methods used.
type (
	sender interface {
		Send(ctx context.Context, p kernel.Principal, in runapp.SendInput) (runapp.AdmitOutput, error)
	}
	takeOver interface {
		TakeOver(ctx context.Context, p kernel.Principal, b kernel.BranchID) error
	}
	turns interface {
		Do(ctx context.Context, p kernel.Principal, b kernel.BranchID, key inboxdomain.IdempotencyKey) ([]inboxdomain.Item, error)
	}
	itemAt interface {
		Do(ctx context.Context, p kernel.Principal, b kernel.BranchID, seq inboxdomain.Seq) (inboxdomain.Item, error)
	}
	withdrawer interface {
		Do(ctx context.Context, p kernel.Principal, id inboxdomain.ItemID) error
	}
	deliverySetter interface {
		Do(ctx context.Context, p kernel.Principal, id inboxdomain.ItemID, d inboxdomain.Delivery) (inboxdomain.Item, error)
	}
	imageStore interface {
		kit.ImageStore
		Sign(ctx context.Context, owner kernel.OwnerID, key string) (filesapp.Signed, error)
	}
)

type deps struct {
	send     sender
	takeOver takeOver
	turns    turns
	itemAt   itemAt
	withdraw withdrawer
	deliver  deliverySetter
	owners   kit.BranchOwners
	images   imageStore
	log      *slog.Logger
}

// Register mounts the old inbox routes on mux over s.
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{send: s.Admission, takeOver: s.SendNow, turns: s.Inbox.Turns, itemAt: s.Inbox.ItemAt,
		withdraw: s.Inbox.Withdraw, deliver: s.Inbox.SetDelivery, owners: kit.Owners{Branches: s.Branches}, images: s.Files, log: s.Log()}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/sessions/{id}/inbox", d.queue)
	mux.HandleFunc("GET /v1/sessions/{id}/inbox", d.list)
	mux.HandleFunc("DELETE /v1/sessions/{id}/inbox/{item}", d.withdrawItem)
	mux.HandleFunc("PATCH /v1/sessions/{id}/inbox/{item}", d.setDelivery)
}

// session authenticates the request and resolves its branch, answering
// 404 for a branch that does not exist and 403 for someone else's.
func (d *deps) session(w http.ResponseWriter, r *http.Request) (kernel.Principal, kernel.BranchID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return p, "", false
	}
	b, err := kit.Session(r.PathValue("id"))
	if err != nil {
		kit.Error(w, d.log, kit.CodeNotFound, kit.ErrNoBranch)
		return p, "", false
	}
	owner, err := d.owners.BranchOwner(r.Context(), b)
	if err != nil {
		d.fail(w, err)
		return p, "", false
	}
	if owner != p.Owner {
		kit.Error(w, d.log, kit.CodeForbidden, errForbidden)
		return p, "", false
	}
	return p, b, true
}
