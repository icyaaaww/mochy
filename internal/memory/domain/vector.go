package domain

import (
	"context"
	"encoding/binary"
	"errors"
	"math"

	"github.com/mochyai/mochy/internal/kernel"
)

// ErrInvalidEmbedding indicates an empty, misaligned, or non-finite embedding vector.
var ErrInvalidEmbedding = errors.New("memory: invalid embedding")

// VectorRecord is one rebuildable card embedding keyed by relative path under
// the memory root.
type VectorRecord struct {
	Owner        kernel.OwnerID
	ScopeID      string
	RelPath      string
	ContentToken string
	Section      string
	Embedding    []float32
}

// VectorQuery searches vectors within one (owner, scope_id), optionally filtered
// to a set of sections.
type VectorQuery struct {
	Owner     kernel.OwnerID
	ScopeID   string
	Sections  []string
	Embedding []float32
	TopK      int
	MinScore  float32
}

// VectorHit is one ranked result returned by VectorIndex.Search.
type VectorHit struct {
	RelPath      string
	Section      string
	ContentToken string
	Score        float32
}

// VectorIndex abstracts optional semantic pre-recall behind a rebuildable index.
// The default deployment wires NoopVectorIndex (disabled); enabling vector
// pre-recall wires the BLOB cosine implementation over memory_vectors.
type VectorIndex interface {
	Upsert(ctx context.Context, rec VectorRecord) error
	Delete(ctx context.Context, owner kernel.OwnerID, scopeID, relPath string) error
	DeleteScope(ctx context.Context, owner kernel.OwnerID, scopeID string) error
	Search(ctx context.Context, q VectorQuery) ([]VectorHit, error)
}

// NoopVectorIndex is the default disabled VectorIndex implementation.
type NoopVectorIndex struct{}

var _ VectorIndex = NoopVectorIndex{}

func (NoopVectorIndex) Upsert(context.Context, VectorRecord) error { return nil }
func (NoopVectorIndex) Delete(context.Context, kernel.OwnerID, string, string) error {
	return nil
}
func (NoopVectorIndex) DeleteScope(context.Context, kernel.OwnerID, string) error { return nil }
func (NoopVectorIndex) Search(context.Context, VectorQuery) ([]VectorHit, error) {
	return nil, nil
}

// EncodeEmbedding encodes v as little-endian IEEE 754 float32 bytes.
func EncodeEmbedding(v []float32) ([]byte, error) {
	if len(v) == 0 {
		return nil, ErrInvalidEmbedding
	}
	out := make([]byte, len(v)*4)
	for i, f := range v {
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return nil, ErrInvalidEmbedding
		}
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(f))
	}
	return out, nil
}

// DecodeEmbedding decodes little-endian IEEE 754 float32 bytes.
func DecodeEmbedding(b []byte) ([]float32, error) {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil, ErrInvalidEmbedding
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		f := math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return nil, ErrInvalidEmbedding
		}
		out[i] = f
	}
	return out, nil
}

// CosineSimilarity computes the cosine similarity between a and b in float64
// precision. Mismatched lengths, empty vectors, zero norms, or non-finite inputs
// return 0.
func CosineSimilarity(a, b []float32) float32 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		normA += x * x
		normB += y * y
	}
	if normA <= 0 || normB <= 0 {
		return 0
	}
	res := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if math.IsNaN(res) || math.IsInf(res, 0) {
		return 0
	}
	return float32(res)
}
