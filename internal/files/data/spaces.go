package data

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store/query"
)

// EnsureSpaceID inserts candidate for owner when absent and returns the
// stored space_id, so concurrent first reads converge on the winning row.
func (s txStore) EnsureSpaceID(owner kernel.OwnerID, candidate string, now time.Time) (string, error) {
	q := query.Of(s.tx)
	if _, err := q.Exec(`INSERT INTO files_spaces (owner, space_id, created_at) VALUES (?, ?, ?) ON CONFLICT (owner) DO NOTHING`,
		string(owner), candidate, now); err != nil {
		return "", err
	}
	var id string
	if err := q.QueryRow(`SELECT space_id FROM files_spaces WHERE owner = ?`, string(owner)).Scan(&id); err != nil {
		return "", fmt.Errorf("files: space id for %s: %w", owner, err)
	}
	return id, nil
}
