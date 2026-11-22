package sql

import (
	"context"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Routes implements app.RouteSource and app.ListingQuery.
type Routes struct{ db store.DB }

var (
	_ app.RouteSource  = (*Routes)(nil)
	_ app.ListingQuery = (*Routes)(nil)
)

func NewRoutes(db store.DB) *Routes { return &Routes{db: db} }

// Load reads the model, its bound channels, the order, the branch's chain,
// the manual switch and the owner's channel health in one snapshot. Bound
// channels that no longer exist are left out.
func (r *Routes) Load(ctx context.Context, owner kernel.OwnerID, model domain.ModelID, branch kernel.BranchID) (app.RouteInputs, error) {
	var in app.RouteInputs
	err := read(ctx, r.db, func(q query.Q) error {
		in = app.RouteInputs{RoutingPolicy: domain.DefaultRoutingPolicy()}
		s, err := loadModel(q, model, "id = ? AND owner IN (?, '')", string(model), string(owner))
		if err != nil {
			return err
		}
		in.Model = domain.RestoreCatalogModel(s)
		if in.Channels, err = loadChannels(q, s.Bindings); err != nil {
			return err
		}
		return loadRouteState(q, &in, owner, branch)
	})
	return in, err
}

// loadRouteState reads the owner's channel order, the branch's chain (none
// for a zero branch, which matches no row), the manual switch, the owner's
// routing policy and the owner's channel failures in one statement; tag says
// which row is which.
func loadRouteState(q query.Q, in *app.RouteInputs, owner kernel.OwnerID, branch kernel.BranchID) error {
	o := string(owner)
	rows, err := q.Query(`SELECT 0 AS tag, pos AS n, channel_id AS s FROM model_channel_order WHERE owner = ?
		UNION ALL SELECT 1, 0, state FROM model_routes WHERE owner = ? AND branch_id = ?
		UNION ALL SELECT 2, manual_channel_switch, routing_policy FROM model_settings WHERE owner = ?
		UNION ALL SELECT 3, failed_at, channel FROM model_channel_failures WHERE owner = ?
		ORDER BY tag, n`, o, o, string(branch), o, o)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var tag, n int64
		var s string
		if err := rows.Scan(&tag, &n, &s); err != nil {
			return err
		}
		switch tag {
		case 0:
			in.Order = append(in.Order, domain.ChannelID(s))
		case 1:
			if in.Route, err = decodeRoute(s); err != nil {
				return err
			}
		case 2:
			in.Manual = n != 0
			ov, err := decodeRoutingOverrides(s)
			if err != nil {
				return err
			}
			in.RoutingPolicy = domain.ApplyRoutingOverrides(domain.DefaultRoutingPolicy(), ov)
		case 3:
			if in.Failures == nil {
				in.Failures = map[string]time.Time{}
			}
			in.Failures[s] = time.UnixMilli(n)
		}
	}
	return rows.Err()
}

func loadChannels(q query.Q, bs []domain.ModelBinding) (map[domain.ChannelID]*domain.Channel, error) {
	out := make(map[domain.ChannelID]*domain.Channel, len(bs))
	if len(bs) == 0 {
		return out, nil
	}
	args := make([]any, len(bs))
	for i, b := range bs {
		args[i] = string(b.Channel)
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(bs)), ", ")
	// Resolution reads no unlinked ids, so these channels carry none; they
	// are never saved.
	rows, err := q.Query(`SELECT `+channelCols+` FROM model_channels WHERE id IN (`+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out[s.ID] = domain.RestoreChannel(s)
	}
	return out, rows.Err()
}

// Keys reads the client keys of ids in one query.
func (r *Routes) Keys(ctx context.Context, ids []domain.ModelID) (map[domain.ModelID]string, error) {
	out := map[domain.ModelID]string{}
	err := read(ctx, r.db, func(q query.Q) error {
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = string(id)
		}
		marks := strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")
		rows, err := q.Query(`SELECT id, client_key FROM model_catalog WHERE id IN (`+marks+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, key string
			if err := rows.Scan(&id, &key); err != nil {
				return err
			}
			out[domain.ModelID(id)] = key
		}
		return rows.Err()
	})
	return out, err
}

// Models lists Owner(owner) and System catalog models in one query, by
// position. Available is whether some bound channel is enabled.
func (r *Routes) Models(ctx context.Context, owner kernel.OwnerID) ([]app.ModelEntry, error) {
	var out []app.ModelEntry
	err := read(ctx, r.db, func(q query.Q) error {
		rows, err := q.Query(`SELECT m.id, m.owner, m.name, m.caps, m.client_key, m.context_window,
			CASE WHEN EXISTS (SELECT 1 FROM model_bindings b JOIN model_channels c ON c.id = b.channel_id
				WHERE b.model_id = m.id AND c.state = ?) THEN 1 ELSE 0 END
			FROM model_catalog m WHERE m.owner IN (?, '') ORDER BY m.owner = '', m.position, m.name, m.id`,
			string(domain.StateEnabled), string(owner))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, rowOwner, name, caps, key string
			var window, avail int64
			if err := rows.Scan(&id, &rowOwner, &name, &caps, &key, &window, &avail); err != nil {
				return err
			}
			c, err := decodeCaps(caps)
			if err != nil {
				return err
			}
			out = append(out, app.ModelEntry{ID: domain.ModelID(id), Key: key, Scope: scopeOf(rowOwner),
				Name: name, ContextWindow: int(window), Caps: c, Available: avail == 1})
		}
		return rows.Err()
	})
	return out, err
}
