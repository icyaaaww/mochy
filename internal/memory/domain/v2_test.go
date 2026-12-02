package domain

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestValidateRelPath(t *testing.T) {
	valid := []string{
		"_global/summary.md",
		"_global/cards/go-style.md",
		"sections/work-mochy/summary.md",
		"sections/work-mochy/cards/db-store.md",
		"summary.md",
	}
	for _, p := range valid {
		if err := ValidateRelPath(p); err != nil {
			t.Errorf("ValidateRelPath(%q) = %v, want nil", p, err)
		}
	}

	invalid := []string{
		"",
		"/",
		"/abs/path.md",
		"_global/",
		"memory:/_global/summary.md",
		"space:/.agents/memories/_global/summary.md",
		"space:/.agents/memories/_global/summary.md",
		"attachment://abc",
		"../escape.md",
		"_global/../secret.md",
		"_global/./summary.md",
		"_global//summary.md",
		"_global\\summary.md",
		"_global/bad\x00.md",
		".",
		"..",
	}
	for _, p := range invalid {
		if err := ValidateRelPath(p); !errors.Is(err, ErrInvalidRelPath) {
			t.Errorf("ValidateRelPath(%q) = %v, want ErrInvalidRelPath", p, err)
		}
	}
}

func TestForkCursorDualSegment(t *testing.T) {
	owner := kernel.OwnerID("u1")
	parent := &Cursor{
		Owner:         owner,
		ScopeID:       DefaultScopeID,
		BranchID:      "parent",
		BranchUpToSeq: 10,
		Tainted:       false,
		ResetEpoch:    3,
	}

	// Fork at seq 6 when parent extracted up to 10: clamp inherited to 6, child starts at 0.
	c1 := ForkCursor(parent, owner, "", "child1", "parent", 6, 3)
	if c1.ScopeID != DefaultScopeID {
		t.Fatalf("ScopeID = %q, want %q", c1.ScopeID, DefaultScopeID)
	}
	if c1.InheritedParentBranch != "parent" || c1.InheritedUpToSeq != 6 || c1.BranchUpToSeq != 0 {
		t.Fatalf("unexpected child1 cursor: %+v", c1)
	}
	if c1.Tainted {
		t.Fatal("child1 should not be tainted")
	}

	// Fork at seq 15 when parent only extracted up to 10: inherited stays 10.
	c2 := ForkCursor(parent, owner, "s1", "child2", "parent", 15, 3)
	if c2.InheritedUpToSeq != 10 || c2.BranchUpToSeq != 0 {
		t.Fatalf("unexpected child2 cursor: %+v", c2)
	}

	// Tainted parent propagates taint even across reset epoch mismatch; stale coverage does not propagate.
	parent.Tainted = true
	c3 := ForkCursor(parent, owner, "s1", "child3", "parent", 8, 4)
	if !c3.Tainted || c3.InheritedUpToSeq != 0 || c3.BranchUpToSeq != 0 || c3.ResetEpoch != 4 {
		t.Fatalf("unexpected child3 cursor: %+v", c3)
	}

	// Nil parent starts clean.
	c4 := ForkCursor(nil, owner, "s1", "child4", "parent", 8, 4)
	if c4.Tainted || c4.InheritedUpToSeq != 0 || c4.BranchUpToSeq != 0 || c4.InheritedParentBranch != "parent" {
		t.Fatalf("unexpected child4 cursor: %+v", c4)
	}
}

func TestEmbeddingCodecAndCosine(t *testing.T) {
	vec := []float32{1, -2.5, 0, 3.25}
	raw, err := EncodeEmbedding(vec)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeEmbedding(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(vec) {
		t.Fatalf("len = %d, want %d", len(got), len(vec))
	}
	for i := range vec {
		if got[i] != vec[i] {
			t.Fatalf("got[%d] = %v, want %v", i, got[i], vec[i])
		}
	}

	if _, err := EncodeEmbedding(nil); !errors.Is(err, ErrInvalidEmbedding) {
		t.Fatalf("EncodeEmbedding(nil) = %v, want ErrInvalidEmbedding", err)
	}
	if _, err := EncodeEmbedding([]float32{float32(math.NaN())}); !errors.Is(err, ErrInvalidEmbedding) {
		t.Fatalf("EncodeEmbedding(NaN) = %v, want ErrInvalidEmbedding", err)
	}
	if _, err := DecodeEmbedding([]byte{1, 2, 3}); !errors.Is(err, ErrInvalidEmbedding) {
		t.Fatalf("DecodeEmbedding(3 bytes) = %v, want ErrInvalidEmbedding", err)
	}

	if sim := CosineSimilarity([]float32{1, 0}, []float32{1, 0}); math.Abs(float64(sim-1)) > 1e-6 {
		t.Fatalf("identical cosine = %v, want 1", sim)
	}
	if sim := CosineSimilarity([]float32{1, 0}, []float32{0, 1}); math.Abs(float64(sim)) > 1e-6 {
		t.Fatalf("orthogonal cosine = %v, want 0", sim)
	}
	if sim := CosineSimilarity([]float32{1, 0}, []float32{-1, 0}); math.Abs(float64(sim+1)) > 1e-6 {
		t.Fatalf("opposite cosine = %v, want -1", sim)
	}
	if sim := CosineSimilarity([]float32{1, 0}, []float32{1}); sim != 0 {
		t.Fatalf("mismatched length cosine = %v, want 0", sim)
	}
	if sim := CosineSimilarity([]float32{0, 0}, []float32{1, 0}); sim != 0 {
		t.Fatalf("zero norm cosine = %v, want 0", sim)
	}

	var noop NoopVectorIndex
	ctx := context.Background()
	if err := noop.Upsert(ctx, VectorRecord{}); err != nil {
		t.Fatal(err)
	}
	if err := noop.Delete(ctx, "u1", DefaultScopeID, "_global/cards/a.md"); err != nil {
		t.Fatal(err)
	}
	if err := noop.DeleteScope(ctx, "u1", DefaultScopeID); err != nil {
		t.Fatal(err)
	}
	hits, err := noop.Search(ctx, VectorQuery{TopK: 5})
	if err != nil || len(hits) != 0 {
		t.Fatalf("noop.Search = %v, %v", hits, err)
	}
}

// A card another card supersedes never reaches the front page, however hot.
func TestSelectActiveCardsLeavesOutSupersededCards(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	old := CardEntry{RelPath: "_global/cards/old.md", Card: Card{ID: "c-old", UpdatedAt: now}}
	fix := CardEntry{RelPath: "_global/cards/new.md", Card: Card{ID: "c-new", UpdatedAt: now, Supersedes: []string{"c-old"}}}
	self := CardEntry{RelPath: "_global/cards/self.md", Card: Card{ID: "c-self", UpdatedAt: now, Supersedes: []string{"c-self"}}}
	stats := map[string]CardStats{old.RelPath: {ReadCount: 100}}
	got := SelectActiveCards([]CardEntry{old, fix, self}, stats, now, 10)
	var paths []string
	for _, c := range got {
		paths = append(paths, c.RelPath)
	}
	if slices.Contains(paths, old.RelPath) || !slices.Contains(paths, fix.RelPath) || !slices.Contains(paths, self.RelPath) {
		t.Fatalf("front page = %v, want the correction and the self-referencing card without the superseded one", paths)
	}
}

// A first line over the budget is cut to what the token estimate allows,
// CJK text included.
func TestTrimToBudgetCutsALongLineByTheEstimate(t *testing.T) {
	for _, line := range []string{strings.Repeat("记", 5000), strings.Repeat("a", 20000)} {
		got := trimToBudget(line, 2000, 10)
		if n := EstimateTokens(got); n > 2000 || n < 1990 {
			t.Fatalf("cut line estimates %d tokens, want just within 2000", n)
		}
		if !utf8.ValidString(got) {
			t.Fatal("cut line is not valid UTF-8")
		}
	}
}
