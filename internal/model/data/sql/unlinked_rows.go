package sql

import (
	"strings"

	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// withUnlinked fills the unlinked ids of snaps, sorted by upstream, in one
// statement.
func withUnlinked(q query.Q, snaps []*domain.ChannelSnapshot) error {
	if len(snaps) == 0 {
		return nil
	}
	byID := make(map[domain.ChannelID]*domain.ChannelSnapshot, len(snaps))
	args := make([]any, len(snaps))
	for i, s := range snaps {
		byID[s.ID], args[i] = s, string(s.ID)
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(snaps)), ", ")
	rows, err := q.Query(`SELECT channel_id, upstream, formats FROM model_unlinked
		WHERE channel_id IN (`+marks+`) ORDER BY channel_id, upstream`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ch, up string
		var fs int64
		if err := rows.Scan(&ch, &up, &fs); err != nil {
			return err
		}
		s := byID[domain.ChannelID(ch)]
		s.Unlinked = append(s.Unlinked, domain.UnlinkedBinding{Upstream: up, Formats: domain.FormatSet(fs)})
	}
	return rows.Err()
}

// writeUnlinked replaces the channel's unlinked ids; the caller holds the
// channel's version CAS in the same transaction.
func writeUnlinked(tx store.Tx, s domain.ChannelSnapshot) error {
	if _, err := query.Of(tx).Exec(`DELETE FROM model_unlinked WHERE channel_id = ?`, string(s.ID)); err != nil {
		return err
	}
	for _, u := range s.Unlinked {
		if _, err := query.Of(tx).Exec(`INSERT INTO model_unlinked (channel_id, upstream, formats) VALUES (?, ?, ?)`,
			string(s.ID), u.Upstream, int64(u.Formats)); err != nil {
			return err
		}
	}
	return nil
}
