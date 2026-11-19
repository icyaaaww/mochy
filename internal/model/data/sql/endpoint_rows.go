package sql

import (
	"encoding/json"

	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// endpointRow is the stored JSON form of one domain.Endpoint, keyed by
// format; none is {} and never null.
type endpointRow struct {
	Mode domain.EndpointMode `json:"mode"`
	URL  string              `json:"url"`
}

func encodeEndpoints(e domain.Endpoints) (string, error) {
	rows := make(map[domain.Format]endpointRow, len(e))
	for f, ep := range e {
		rows[f] = endpointRow{Mode: ep.Mode, URL: ep.URL}
	}
	b, err := json.Marshal(rows)
	return string(b), err
}

func decodeEndpoints(s string) (domain.Endpoints, error) {
	var rows map[domain.Format]endpointRow
	if err := json.Unmarshal([]byte(s), &rows); err != nil {
		return nil, err
	}
	out := make(domain.Endpoints, len(rows))
	for f, r := range rows {
		out[f] = domain.Endpoint{Mode: r.Mode, URL: r.URL}
	}
	return out, nil
}

// narrowBindings narrows the formats of the model bindings of channel to
// formats (domain.NarrowFormats) and bumps the version of each model it
// changes, so a model save read before it conflicts instead of writing the
// old formats back. Both statements compute from the row as it is when
// written, keyed by channel: a model save committing in between (it
// rewrites every binding of its model) is never overwritten by stale
// values. The bump goes first and locks the model rows, as a model save
// does, so the two never wait on each other in opposite orders.
func narrowBindings(tx store.Tx, channel domain.ChannelID, formats []domain.Format) error {
	if len(formats) == 0 {
		return nil
	}
	mask, err := domain.NewFormatSet(formats)
	if err != nil {
		return err
	}
	first, err := domain.NewFormatSet(formats[:1])
	if err != nil {
		return err
	}
	const narrows = `channel_id = ? AND formats <> 0 AND (formats & ?) <> formats`
	m, c := int64(mask), string(channel)
	if _, err := query.Of(tx).Exec(`UPDATE model_catalog SET version = version + 1
		WHERE id IN (SELECT model_id FROM model_bindings WHERE `+narrows+`)`, c, m); err != nil {
		return err
	}
	_, err = query.Of(tx).Exec(`UPDATE model_bindings SET formats = CASE WHEN (formats & ?) = 0 THEN ? ELSE formats & ? END
		WHERE `+narrows, m, int64(first), m, c, m)
	return err
}
