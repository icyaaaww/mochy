package data

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// BlobVectorIndex implements domain.VectorIndex over memory_vectors using raw
// float32 BLOBs and in-process cosine similarity, keeping SQLite and PostgreSQL
// behavior identical.
type BlobVectorIndex struct {
	db store.DB
}

var _ domain.VectorIndex = (*BlobVectorIndex)(nil)

// NewBlobVectorIndex constructs a BlobVectorIndex backed by db.
func NewBlobVectorIndex(db store.DB) *BlobVectorIndex {
	return &BlobVectorIndex{db: db}
}

// Upsert stores or replaces one card's embedding in memory_vectors.
func (idx *BlobVectorIndex) Upsert(ctx context.Context, rec domain.VectorRecord) error {
	if err := domain.ValidateRelPath(rec.RelPath); err != nil {
		return fmt.Errorf("memory: upsert vector %q: %w", rec.RelPath, err)
	}
	blob, err := domain.EncodeEmbedding(rec.Embedding)
	if err != nil {
		return fmt.Errorf("memory: upsert vector %q: %w", rec.RelPath, err)
	}
	sc := domain.NormalizeScopeID(rec.ScopeID)
	return idx.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`INSERT INTO memory_vectors (owner, scope_id, rel_path, content_token, section, embedding)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (owner, scope_id, rel_path) DO UPDATE SET
	content_token = excluded.content_token,
	section = excluded.section,
	embedding = excluded.embedding`,
			string(rec.Owner), sc, rec.RelPath, rec.ContentToken, rec.Section, blob)
		return wrap("upsert vector", err)
	})
}

// Delete removes one card's embedding from memory_vectors.
func (idx *BlobVectorIndex) Delete(ctx context.Context, owner kernel.OwnerID, scopeID, relPath string) error {
	if err := domain.ValidateRelPath(relPath); err != nil {
		return fmt.Errorf("memory: delete vector %q: %w", relPath, err)
	}
	sc := domain.NormalizeScopeID(scopeID)
	return idx.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(
			`DELETE FROM memory_vectors WHERE owner = ? AND scope_id = ? AND rel_path = ?`,
			string(owner), sc, relPath,
		)
		return wrap("delete vector", err)
	})
}

// DeleteScope removes all embeddings belonging to (owner, scope_id).
func (idx *BlobVectorIndex) DeleteScope(ctx context.Context, owner kernel.OwnerID, scopeID string) error {
	sc := domain.NormalizeScopeID(scopeID)
	return idx.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(
			`DELETE FROM memory_vectors WHERE owner = ? AND scope_id = ?`,
			string(owner), sc,
		)
		return wrap("delete scope vectors", err)
	})
}

// Search loads candidate embeddings for (owner, scope_id) (optionally restricted
// to q.Sections), scores them by exact in-process cosine similarity, filters by
// q.MinScore, and returns up to q.TopK hits sorted deterministically by
// (Score DESC, RelPath ASC).
func (idx *BlobVectorIndex) Search(ctx context.Context, q domain.VectorQuery) ([]domain.VectorHit, error) {
	if q.TopK <= 0 || len(q.Embedding) == 0 {
		return nil, nil
	}
	sc := domain.NormalizeScopeID(q.ScopeID)
	var hits []domain.VectorHit
	err := idx.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		hits = nil
		stmt := `SELECT rel_path, section, content_token, embedding FROM memory_vectors WHERE owner = ? AND scope_id = ?`
		args := []any{string(q.Owner), sc}
		if len(q.Sections) > 0 {
			stmt += ` AND section IN (?` + strings.Repeat(`, ?`, len(q.Sections)-1) + `)`
			for _, sec := range q.Sections {
				args = append(args, sec)
			}
		}
		rows, err := query.Of(h).Query(stmt, args...)
		if err != nil {
			return wrap("query vectors", err)
		}
		defer rows.Close()
		for rows.Next() {
			var (
				relPath string
				section string
				token   string
				raw     []byte
			)
			if err := rows.Scan(&relPath, &section, &token, &raw); err != nil {
				return wrap("scan vector", err)
			}
			vec, err := domain.DecodeEmbedding(raw)
			if err != nil {
				return fmt.Errorf("memory: corrupt embedding for %q: %w", relPath, err)
			}
			score := domain.CosineSimilarity(q.Embedding, vec)
			if score < q.MinScore {
				continue
			}
			hits = append(hits, domain.VectorHit{
				RelPath:      relPath,
				Section:      section,
				ContentToken: token,
				Score:        score,
			})
		}
		return wrap("iterate vectors", rows.Err())
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(hits, func(a, b domain.VectorHit) int {
		if c := cmp.Compare(b.Score, a.Score); c != 0 {
			return c
		}
		return cmp.Compare(a.RelPath, b.RelPath)
	})
	if len(hits) > q.TopK {
		hits = hits[:q.TopK]
	}
	return hits, nil
}
