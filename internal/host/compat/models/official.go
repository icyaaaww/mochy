package models

import (
	"context"
	"fmt"
	"net/http"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// officialOut is old OfficialChannelResponse.
type officialOut struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Models   []string `json:"models"`
	Balance  *float64 `json:"balance"`
	Position *int     `json:"position"`
}

// listOfficial is GET /v1/providers/official: the deployment's channels in
// deployment order with the catalog models each serves, the owner's
// balance in credits on each with one, read the way the first use reads
// it, granting it, and its place in the owner's channel order, which the
// providers' positions share; none is {"channels": []}, as old
// OfficialChannels.List with no channels. Unlike routing, a balance that
// cannot be read fails the list.
func (d *deps) listOfficial(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	out, err := d.officials(r.Context(), owner)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string][]officialOut{"channels": out})
}

func (d *deps) officials(ctx context.Context, owner kernel.OwnerID) ([]officialOut, error) {
	cs, err := d.settings.OfficialChannels(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := make([]officialOut, len(cs))
	for i, c := range cs {
		out[i] = officialOut{ID: c.Key, Name: c.Name, Label: c.Label, Models: c.Models, Position: c.Position}
		if c.Grant != nil {
			micro, err := d.balances.Do(ctx, owner, c.Key, *c.Grant)
			if err != nil {
				return nil, fmt.Errorf("balance on %s: %w", c.Key, err)
			}
			b := usagedomain.Credits(micro)
			out[i].Balance = &b
		}
	}
	return out, nil
}
